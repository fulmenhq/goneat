package schemaengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Admission failure reasons.
const (
	ReasonInvalidJSON       = "invalid-json"
	ReasonLimit             = "limit-exceeded"
	ReasonUnsupportedOption = "unsupported-option"
	ReasonDialect           = "unsupported-dialect"
	ReasonUnknownFormat     = "unknown-format"
	ReasonResource          = "resource"
	ReasonUnresolvedRef     = "unresolved-reference"
	ReasonInvalidSchema     = "invalid-schema"
)

// AdmissionError means the schema was not evaluated. It is distinct from an
// instance failing validation.
type AdmissionError struct {
	Reason   string
	Location string
	Detail   string
	Err      error

	missingResourceURL string
}

// MissingResourceURL reports the resolved absolute document URI (without
// fragment) when compilation failed because the closed loader requested an
// absent document. It returns ("", false) for all other admission failures,
// including missing local pointers/anchors, malformed or prohibited URIs,
// invalid bytes, conflicting IDs, limits, and unsupported dialects.
//
// The returned URI is unredacted machine input that may contain sensitive
// query parameters or credentials; callers must not log it verbatim. A
// reported miss conveys no authorization to fetch the URI.
func (e *AdmissionError) MissingResourceURL() (string, bool) {
	if e == nil || e.missingResourceURL == "" {
		return "", false
	}
	return e.missingResourceURL, true
}

func (e *AdmissionError) Error() string {
	var b strings.Builder
	b.WriteString("schema not admitted (")
	b.WriteString(e.Reason)
	b.WriteString(")")
	if e.Location != "" {
		b.WriteString(" at ")
		b.WriteString(redactURL(e.Location))
	}
	if e.Detail != "" {
		b.WriteString(": ")
		b.WriteString(redactURLsInText(e.Detail))
	}
	if e.Err != nil {
		b.WriteString(": ")
		b.WriteString(redactedErrText(e.Err, e.missingResourceURL))
	}
	return SafeText(b.String())
}

// redactURL strips userinfo, query, and fragment components from a URI so
// sensitive tokens or credentials do not appear in diagnostic error text.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && (u.IsAbs() || strings.HasPrefix(raw, "//")) {
		u.User = nil
		u.RawQuery = ""
		u.ForceQuery = false
		u.Fragment = ""
		u.RawFragment = ""
		return u.String()
	}
	// Fallback for malformed URLs that may still carry #frag, ?query, or user:pass@.
	s := raw
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '?'); i >= 0 {
		s = s[:i]
	}
	prefixEnd := -1
	if sep := strings.Index(s, "://"); sep >= 0 {
		prefixEnd = sep + 3
	} else if strings.HasPrefix(s, "//") {
		prefixEnd = 2
	}
	if prefixEnd >= 0 {
		rest := s[prefixEnd:]
		slash := strings.IndexByte(rest, '/')
		authority := rest
		if slash >= 0 {
			authority = rest[:slash]
		}
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			s = s[:prefixEnd] + rest[at+1:]
		}
	}
	return s
}

var (
	quotedTokenRe       = regexp.MustCompile(`"(?:\\.|[^"\\])*"`)
	singleQuotedTokenRe = regexp.MustCompile(`'(?:\\.|[^'\\])*'`)
	urlTokenRe          = regexp.MustCompile(`(?:[A-Za-z][A-Za-z0-9+.-]*:|//)[^\s"<>]+`)
)

func isSchemeAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isSchemeChar(c byte) bool {
	return isSchemeAlpha(c) || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
}

func looksLikeRedactableURI(s string) bool {
	if strings.Contains(s, "://") || strings.HasPrefix(s, "//") {
		return true
	}
	if !strings.ContainsAny(s, "?#") {
		return false
	}
	colon := strings.IndexByte(s, ':')
	if colon <= 0 {
		return false
	}
	for i := 0; i < colon; i++ {
		if i == 0 && !isSchemeAlpha(s[i]) {
			return false
		}
		if !isSchemeChar(s[i]) {
			return false
		}
	}
	return true
}

func redactURLsInText(s string) string {
	if !strings.ContainsAny(s, ":/?#") {
		return s
	}
	// First redact double- and single-quoted URI literals as atomic spans so
	// spaces, escaped quotes, or angle brackets inside a query cannot split the token.
	s = quotedTokenRe.ReplaceAllStringFunc(s, func(q string) string {
		unq, err := strconv.Unquote(q)
		if err != nil || (!looksLikeRedactableURI(unq) && !strings.Contains(unq, "?")) {
			return q
		}
		return strconv.Quote(redactURL(unq))
	})
	s = singleQuotedTokenRe.ReplaceAllStringFunc(s, func(q string) string {
		inner := q[1 : len(q)-1]
		if !looksLikeRedactableURI(inner) && !strings.Contains(inner, "?") {
			return q
		}
		return "'" + redactURL(inner) + "'"
	})
	return urlTokenRe.ReplaceAllStringFunc(s, func(tok string) string {
		if !looksLikeRedactableURI(tok) {
			return tok
		}
		return redactURL(tok)
	})
}

func redactedErrText(err error, missingURL string) string {
	var le *jsonschema.LoadURLError
	if errors.As(err, &le) {
		return fmt.Sprintf("loading %q: %s", redactURL(le.URL), redactURLsInText(le.Err.Error()))
	}
	msg := err.Error()
	if missingURL != "" && strings.Contains(msg, missingURL) {
		msg = strings.ReplaceAll(msg, missingURL, redactURL(missingURL))
	}
	return redactURLsInText(msg)
}

func (e *AdmissionError) Unwrap() error { return e.Err }

// Limits bound the work a schema can cause before and during compilation.
type Limits struct {
	MaxSchemaBytes   int // per admitted document
	MaxInstanceBytes int // for ValidateJSON
	MaxDepth         int // JSON nesting depth per document
	MaxResources     int // admitted resources besides the root
	MaxSchemaNodes   int // compiled schema objects, across all references
	MaxPatternBytes  int // pattern and patternProperties sources
}

// DefaultLimits are generous for configuration and SBOM schemas while
// bounding hostile input.
func DefaultLimits() Limits {
	return Limits{
		MaxSchemaBytes:   8 << 20,
		MaxInstanceBytes: 64 << 20,
		MaxDepth:         256,
		MaxResources:     512,
		MaxSchemaNodes:   200000,
		MaxPatternBytes:  4096,
	}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxSchemaBytes > 0 {
		d.MaxSchemaBytes = l.MaxSchemaBytes
	}
	if l.MaxInstanceBytes > 0 {
		d.MaxInstanceBytes = l.MaxInstanceBytes
	}
	if l.MaxDepth > 0 {
		d.MaxDepth = l.MaxDepth
	}
	if l.MaxResources > 0 {
		d.MaxResources = l.MaxResources
	}
	if l.MaxSchemaNodes > 0 {
		d.MaxSchemaNodes = l.MaxSchemaNodes
	}
	if l.MaxPatternBytes > 0 {
		d.MaxPatternBytes = l.MaxPatternBytes
	}
	return d
}

// admitDocument applies byte and depth budgets, then decodes with exact
// numbers.
func admitDocument(name string, data []byte, lim Limits) (any, error) {
	loc := redactURL(name)
	if len(data) > lim.MaxSchemaBytes {
		return nil, &AdmissionError{Reason: ReasonLimit, Location: loc,
			Detail: fmt.Sprintf("%d bytes exceed the limit of %d", len(data), lim.MaxSchemaBytes)}
	}
	if err := checkDepth(data, lim.MaxDepth); err != nil {
		reason := ReasonLimit
		if !strings.Contains(err.Error(), "nesting depth exceeds") {
			reason = ReasonInvalidJSON
		}
		return nil, &AdmissionError{Reason: reason, Location: loc, Err: err}
	}
	doc, err := DecodeJSON(data, 0)
	if err != nil {
		return nil, &AdmissionError{Reason: ReasonInvalidJSON, Location: loc, Err: err}
	}
	return doc, nil
}

func checkDepth(data []byte, max int) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // numbers such as 1e1000 must not end the scan early
	depth := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("JSON nesting could not be scanned: %w", err)
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
				if depth > max {
					return fmt.Errorf("nesting depth exceeds the limit of %d", max)
				}
			default:
				depth--
			}
		}
	}
}

func requireAbsoluteURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: "resource URL must be absolute"}
	}
	if u.Fragment != "" {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: "resource URL must not contain a fragment"}
	}
	if u.Opaque == "" {
		if err := checkRawPath(s); err != nil {
			return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: err.Error()}
		}
	}
	if err := checkRFC3986Component(u.RawQuery, "query"); err != nil {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: err.Error()}
	}
	if err := checkRFC3986Component(u.Opaque, "opaque"); err != nil {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: err.Error()}
	}
	if strings.EqualFold(u.Scheme, "file") {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: "file URLs are not admitted; pass document bytes"}
	}
	if isMetaschemaHost(u) {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(s), Detail: "json-schema.org URLs are reserved for the embedded metaschemas"}
	}
	return nil
}

// checkRawPath validates the raw hierarchical path segment of s against
// RFC 3986 pchar / "/" so brackets, braces, or spaces in paths are rejected.
func checkRawPath(s string) error {
	// Trim query and fragment.
	p := s
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	// Strip scheme and optional //authority.
	if sep := strings.Index(p, "://"); sep >= 0 {
		rest := p[sep+3:]
		slash := strings.IndexByte(rest, '/')
		if slash < 0 {
			return nil
		}
		p = rest[slash:]
	} else if colon := strings.IndexByte(p, ':'); colon >= 0 {
		p = p[colon+1:]
	}
	return checkRFC3986Component(p, "path")
}

// checkRFC3986Component validates that s contains only RFC 3986 query/opaque
// characters (unreserved / pct-encoded / sub-delims / ":" / "@" / "/" / "?").
func checkRFC3986Component(s, kind string) error {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '%' {
			if i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) {
				return fmt.Errorf("resource URL contains malformed percent-encoding in %s", kind)
			}
			i += 2
			continue
		}
		if !isRFC3986QueryChar(c) {
			return fmt.Errorf("resource URL contains invalid %s characters", kind)
		}
	}
	return nil
}

func isRFC3986QueryChar(c byte) bool {
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
		return true
	}
	switch c {
	case '-', '.', '_', '~', '!', '$', '&', '\'', '(', ')', '*', '+', ',', ';', '=', ':', '@', '/', '?':
		return true
	}
	return false
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isMetaschemaHost(u *url.URL) bool {
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	return host == "json-schema.org"
}

func stripEmptyFragment(s string) string {
	return strings.TrimSuffix(s, "#")
}

func stripFragment(s string) string {
	if base, _, ok := strings.Cut(s, "#"); ok {
		return base
	}
	return s
}

// normalizeDocumentURL canonicalizes an absolute document URI (without
// fragment) to match jsonschema/v6 reference resolution (lowercase scheme and
// net/url.ResolveReference normalization).
func normalizeDocumentURL(s string) string {
	s = stripEmptyFragment(s)
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() {
		return s
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Fragment = ""
	u.RawFragment = ""
	if u.Opaque == "" {
		u = u.ResolveReference(&url.URL{})
	}
	return u.String()
}

// declaredID returns the top-level $id (or draft-04 id) of a document.
func declaredID(doc any) (string, bool) {
	obj, ok := doc.(map[string]any)
	if !ok {
		return "", false
	}
	for _, k := range []string{"$id", "id"} {
		if s, ok := obj[k].(string); ok && s != "" {
			if k == "id" && !isDraft4(obj) {
				continue
			}
			return s, true
		}
	}
	return "", false
}

func isDraft4(obj map[string]any) bool {
	s, _ := obj["$schema"].(string)
	return knownDrafts[normalizeDialectURL(s)] == "draft-04"
}

// rootBase picks the URL the root is compiled under. An absolute top-level
// $id must agree with an explicit BaseURL; with neither, a content-addressed
// base URL is used.
func rootBase(doc any, raw []byte, explicit string) (string, error) {
	if explicit != "" {
		if err := requireAbsoluteURL(explicit); err != nil {
			return "", err
		}
	}
	id, hasID := declaredID(doc)
	if hasID {
		u, err := url.Parse(id)
		if err == nil && u.IsAbs() {
			if err := requireAbsoluteURL(id); err != nil {
				return "", err
			}
			normID := normalizeDocumentURL(id)
			if explicit != "" && normalizeDocumentURL(explicit) != normID {
				return "", &AdmissionError{Reason: ReasonResource, Location: redactURL(explicit),
					Detail: fmt.Sprintf("root $id \"%s\" conflicts with the base URL", redactURL(normID))}
			}
			return normID, nil
		}
	}
	if explicit != "" {
		return normalizeDocumentURL(explicit), nil
	}
	return contentBaseURL(raw), nil
}

// knownDrafts maps normalised dialect URLs to draft names. The unversioned
// json-schema.org/schema alias is deliberately absent: it means "latest" and
// would change meaning with the engine version.
var knownDrafts = map[string]string{
	"json-schema.org/draft-04/schema":      "draft-04",
	"json-schema.org/draft-06/schema":      "draft-06",
	"json-schema.org/draft-07/schema":      "draft-07",
	"json-schema.org/draft/2019-09/schema": "draft/2019-09",
	"json-schema.org/draft/2020-12/schema": "draft/2020-12",
}

func normalizeDialectURL(s string) string {
	s = stripEmptyFragment(s)
	if r, ok := strings.CutPrefix(s, "http://"); ok {
		return r
	}
	r, _ := strings.CutPrefix(s, "https://")
	return r
}

// rootDialect reports the root's effective dialect and where it came from.
func rootDialect(doc any, defaultName string) (dialect, source string, err error) {
	obj, ok := doc.(map[string]any)
	if !ok {
		return defaultName, "defaulted", nil
	}
	raw, present := obj["$schema"]
	if !present {
		return defaultName, "defaulted", nil
	}
	return checkDialectDecl(raw, "/$schema")
}

// checkDialectDecl applies the dialect policy to one $schema value. It is
// used for the root, for every admitted resource, and for every schema object
// the engine compiles, so a referenced or embedded resource cannot declare a
// dialect the root could not.
func checkDialectDecl(raw any, loc string) (dialect, source string, err error) {
	s, ok := raw.(string)
	if !ok {
		return "", "", &AdmissionError{Reason: ReasonDialect, Location: loc, Detail: "$schema must be a string"}
	}
	if name, ok := knownDrafts[normalizeDialectURL(s)]; ok {
		return name, "declared", nil
	}
	if normalizeDialectURL(s) == "json-schema.org/schema" {
		return "", "", &AdmissionError{Reason: ReasonDialect, Location: loc,
			Detail: "the unversioned json-schema.org/schema dialect is not pinned; declare a specific draft"}
	}
	u, perr := url.Parse(s)
	if perr != nil || !u.IsAbs() {
		return "", "", &AdmissionError{Reason: ReasonDialect, Location: loc,
			Detail: fmt.Sprintf("\"%s\" is not an absolute dialect URI", redactURL(s))}
	}
	if isMetaschemaHost(u) {
		return "", "", &AdmissionError{Reason: ReasonDialect, Location: loc,
			Detail: fmt.Sprintf("\"%s\" is not a recognised JSON Schema dialect", redactURL(s))}
	}
	// A custom metaschema: it must be an admitted resource (whose own
	// $schema is checked on admission), and the engine enforces its
	// declared vocabularies.
	return stripEmptyFragment(s), "metaschema", nil
}

// closedLoader serves only admitted documents. The engine serves its own
// embedded draft metaschemas before consulting the loader.
type closedLoader struct {
	docs       map[string]any
	missingURL string
}

func newClosedLoader() *closedLoader { return &closedLoader{docs: map[string]any{}} }

func (l *closedLoader) admit(u string, doc any) error {
	return l.admitDoc(u, doc, true)
}

func (l *closedLoader) admitRoot(u string, doc any, explicitBase bool) error {
	return l.admitDoc(u, doc, explicitBase)
}

func (l *closedLoader) admitDoc(u string, doc any, checkRelativeID bool) error {
	u = normalizeDocumentURL(u)
	if _, dup := l.docs[u]; dup {
		return &AdmissionError{Reason: ReasonResource, Location: redactURL(u), Detail: "resource admitted twice"}
	}
	if obj, ok := doc.(map[string]any); ok {
		if raw, present := obj["$schema"]; present {
			if _, _, err := checkDialectDecl(raw, redactURL(u)+"#/$schema"); err != nil {
				return err
			}
		}
	}
	if id, ok := declaredID(doc); ok {
		if pu, err := url.Parse(id); err == nil {
			var resolved string
			if pu.IsAbs() {
				resolved = normalizeDocumentURL(id)
			} else if checkRelativeID && !strings.HasPrefix(id, "#") {
				if baseU, berr := url.Parse(u); berr == nil && baseU.Opaque == "" {
					resolved = normalizeDocumentURL(baseU.ResolveReference(pu).String())
				}
			}
			if resolved != "" && resolved != u {
				return &AdmissionError{Reason: ReasonResource, Location: redactURL(u),
					Detail: fmt.Sprintf("resource declares $id %q", redactURL(id))}
			}
		}
	}
	l.docs[u] = doc
	return nil
}

var errNotAdmitted = errors.New("reference is not in the admitted resource set")

func (l *closedLoader) Load(u string) (any, error) {
	if doc, ok := l.docs[normalizeDocumentURL(u)]; ok {
		return doc, nil
	}
	docURL := stripFragment(u)
	if l.missingURL == "" && requireAbsoluteURL(docURL) == nil {
		l.missingURL = normalizeDocumentURL(docURL)
	}
	return nil, errNotAdmitted
}

// admission is a compile-time vocabulary hook. The engine calls it for every
// schema object it compiles, including reference targets, so the checks see
// exactly the executable schema locations of each dialect.
type admission struct {
	limits       Limits
	nodes        int
	err          *AdmissionError
	effectiveIDs map[string]string // normalized effective resource URI -> owning normalized document URI
}

const admissionVocabURL = "urn:goneat:vocab:admission"

func (a *admission) vocabulary() *jsonschema.Vocabulary {
	return &jsonschema.Vocabulary{
		URL:     admissionVocabURL,
		Compile: a.compile,
	}
}

func (a *admission) fail(e *AdmissionError) (jsonschema.SchemaExt, error) {
	if a.err == nil {
		a.err = e
	}
	return nil, e
}

func (a *admission) compile(ctx *jsonschema.CompilerContext, obj map[string]any) (jsonschema.SchemaExt, error) {
	a.nodes++
	if a.nodes > a.limits.MaxSchemaNodes {
		return a.fail(&AdmissionError{Reason: ReasonLimit,
			Detail: fmt.Sprintf("more than %d schema objects", a.limits.MaxSchemaNodes)})
	}
	if raw, present := obj["$schema"]; present {
		if _, _, err := checkDialectDecl(raw, ""); err != nil {
			var ae *AdmissionError
			errors.As(err, &ae)
			return a.fail(ae)
		}
	}
	// The engine resolves any relative reference against an opaque base
	// (such as a URN) to that base itself, so such a reference silently
	// becomes a self-reference. Refuse relative references whose own
	// resource base is opaque.
	for _, kw := range []string{"$ref", "$dynamicRef", "$recursiveRef"} {
		ref, ok := obj[kw].(string)
		if !ok || strings.HasPrefix(ref, "#") {
			continue
		}
		if u, err := url.Parse(ref); err == nil && u.IsAbs() {
			continue
		}
		base, ok := resourceBase(ctx)
		if !ok {
			return a.fail(&AdmissionError{Reason: ReasonUnsupportedOption,
				Detail: "cannot determine the resource base for a relative reference"})
		}
		if bu, err := url.Parse(base); err != nil || bu.Opaque != "" {
			return a.fail(&AdmissionError{Reason: ReasonUnresolvedRef,
				Detail: fmt.Sprintf("relative %s %q cannot be resolved against opaque base %q", kw, redactURL(ref), redactURL(base))})
		}
	}
	embedded := inEmbeddedMetaschema(ctx)
	// Reject nested or relative $id declarations whose effective resolved
	// identity collides with an admitted document (root or resource) or with
	// another document's effective resource identity.
	if !embedded && a.effectiveIDs != nil {
		doc, okDoc := documentURL(ctx)
		base, okBase := resourceBase(ctx)
		if !okDoc || !okBase {
			return a.fail(&AdmissionError{Reason: ReasonUnsupportedOption,
				Detail: "cannot determine schema document or resource identity"})
		}
		normDoc := normalizeDocumentURL(doc)
		normBase := normalizeDocumentURL(base)
		if normBase != "" && normBase != normDoc {
			if owner, exists := a.effectiveIDs[normBase]; exists && owner != normDoc {
				return a.fail(&AdmissionError{Reason: ReasonResource, Location: redactURL(normBase),
					Detail: "effective schema $id conflicts with another admitted resource"})
			}
			a.effectiveIDs[normBase] = normDoc
		}
	}
	// json-schema.org identities belong to the embedded metaschemas. A user
	// schema may not claim one with a nested $id (or draft-04 id).
	if !embedded {
		for _, kw := range []string{"$id", "id"} {
			id, ok := obj[kw].(string)
			if !ok {
				continue
			}
			if u, err := url.Parse(id); err == nil && isMetaschemaHost(u) {
				return a.fail(&AdmissionError{Reason: ReasonResource, Location: redactURL(id),
					Detail: "json-schema.org URLs are reserved for the embedded metaschemas"})
			}
		}
	}
	if f, ok := obj["format"].(string); ok && !isKnownFormat(f) && !embedded {
		return a.fail(&AdmissionError{Reason: ReasonUnknownFormat,
			Detail: fmt.Sprintf("format \"%s\" is not supported; refusing to skip an asserted format", f)})
	}
	return nil, nil
}

// embeddedMetaschemaDocs are the documents jsonschema/v6 v6.0.3 embeds
// (metaschemas/ in the module), by path on json-schema.org.
var embeddedMetaschemaDocs = map[string]bool{
	"draft-04/schema":                      true,
	"draft-06/schema":                      true,
	"draft-07/schema":                      true,
	"draft/2019-09/schema":                 true,
	"draft/2019-09/meta/core":              true,
	"draft/2019-09/meta/applicator":        true,
	"draft/2019-09/meta/validation":        true,
	"draft/2019-09/meta/meta-data":         true,
	"draft/2019-09/meta/format":            true,
	"draft/2019-09/meta/content":           true,
	"draft/2020-12/schema":                 true,
	"draft/2020-12/meta/core":              true,
	"draft/2020-12/meta/applicator":        true,
	"draft/2020-12/meta/unevaluated":       true,
	"draft/2020-12/meta/validation":        true,
	"draft/2020-12/meta/meta-data":         true,
	"draft/2020-12/meta/format-annotation": true,
	"draft/2020-12/meta/format-assertion":  true,
	"draft/2020-12/meta/content":           true,
}

// isEmbeddedMetaschemaURL reports whether u names one of the engine's
// embedded metaschema documents exactly.
func isEmbeddedMetaschemaURL(u string) bool {
	pu, err := url.Parse(stripEmptyFragment(u))
	if err != nil || !isMetaschemaHost(pu) || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Fragment != "" || pu.RawQuery != "" || pu.User != nil || pu.Port() != "" {
		return false
	}
	return embeddedMetaschemaDocs[strings.TrimPrefix(pu.Path, "/")]
}

// inEmbeddedMetaschema reports whether the schema being compiled comes from
// one of the engine's embedded metaschema documents. It is decided by the
// URL of the document the schema was loaded from, not by its resource base:
// a nested $id can move the base, but not the document. User documents never
// have a json-schema.org document URL (the closed loader and root admission
// refuse it). Their format names (such as draft-04's "uriref") are the
// draft's own and are exempt from the unknown-format refusal; the engine does
// not assert names it does not know. If the document URL cannot be read, the
// schema is not exempt.
func inEmbeddedMetaschema(ctx *jsonschema.CompilerContext) bool {
	doc, ok := documentURL(ctx)
	return ok && isEmbeddedMetaschemaURL(doc)
}

// documentURL returns the URL of the document the schema being compiled was
// loaded from (objCompiler.r.url in jsonschema/v6 v6.0.3), read through
// reflection without side effects. ok is false if the internals change.
func documentURL(ctx *jsonschema.CompilerContext) (doc string, ok bool) {
	v := reflect.ValueOf(ctx)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return "", false
	}
	c := v.Elem().FieldByName("c")
	if !c.IsValid() || c.Kind() != reflect.Pointer || c.IsNil() {
		return "", false
	}
	r := c.Elem().FieldByName("r")
	if !r.IsValid() || r.Kind() != reflect.Pointer || r.IsNil() {
		return "", false
	}
	u := r.Elem().FieldByName("url")
	if !u.IsValid() || u.Kind() != reflect.String {
		return "", false
	}
	return u.String(), true
}

// resourceBase returns the base URI the engine resolves this schema's
// references against (objCompiler.res.id in jsonschema/v6 v6.0.3). It reads
// the value through reflection and has no side effects: it does not enqueue
// or compile anything. If the engine's internals change, ok is false and the
// caller fails closed; TestResourceBaseIntrospection pins this.
func resourceBase(ctx *jsonschema.CompilerContext) (base string, ok bool) {
	v := reflect.ValueOf(ctx)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return "", false
	}
	c := v.Elem().FieldByName("c")
	if !c.IsValid() || c.Kind() != reflect.Pointer || c.IsNil() {
		return "", false
	}
	res := c.Elem().FieldByName("res")
	if !res.IsValid() || res.Kind() != reflect.Pointer || res.IsNil() {
		return "", false
	}
	id := res.Elem().FieldByName("id")
	if !id.IsValid() || id.Kind() != reflect.String {
		return "", false
	}
	return id.String(), true
}

// boundedRegexp is Go's RE2 regexp.Compile with the pattern budget applied
// before compilation. The budget only applies while the schema is being
// compiled (pattern and patternProperties); validating instances against the
// "regex" format afterwards is unaffected.
type boundedRegexp struct {
	max       int
	compiling atomic.Bool
	tripped   atomic.Bool // the budget refused a pattern during compilation
}

var errPatternBudget = errors.New("pattern exceeds the byte budget")

func (b *boundedRegexp) engine(s string) (jsonschema.Regexp, error) {
	if b.compiling.Load() && len(s) > b.max {
		b.tripped.Store(true)
		return nil, fmt.Errorf("%w: %d bytes, limit %d", errPatternBudget, len(s), b.max)
	}
	return regexp.Compile(s)
}

// toAdmissionError classifies engine compile errors. missingURL is the first
// admissible absent document URI observed by the closed loader during this
// compilation, if any.
func toAdmissionError(err error, missingURL string) error {
	var ae *AdmissionError
	if errors.As(err, &ae) {
		return ae
	}
	reason := ReasonInvalidSchema
	var le *jsonschema.LoadURLError
	var re *jsonschema.InvalidRegexError
	switch {
	case errors.Is(err, errPatternBudget):
		reason = ReasonLimit
	case errors.As(err, &re) && errors.Is(re.Err, errPatternBudget):
		reason = ReasonLimit
	case errors.As(err, &le):
		reason = ReasonUnresolvedRef
	case errors.Is(err, errNotAdmitted):
		reason = ReasonUnresolvedRef
	}
	var ud *jsonschema.UnsupportedDraftError
	var uv *jsonschema.UnsupportedVocabularyError
	if errors.As(err, &ud) || errors.As(err, &uv) {
		reason = ReasonDialect
	}
	if missingURL != "" && reason == ReasonInvalidSchema {
		reason = ReasonUnresolvedRef
	}
	out := &AdmissionError{Reason: reason, Err: err}
	if missingURL != "" && reason == ReasonUnresolvedRef {
		out.missingResourceURL = missingURL
	}
	return out
}
