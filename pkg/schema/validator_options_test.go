package schema_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/fulmenhq/goneat/pkg/schema"
)

func assertMissingURL(t *testing.T, err error, wantURL string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with missing URL %q, got nil", wantURL)
	}
	var ae *schema.AdmissionError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *schema.AdmissionError, got %T: %v", err, err)
	}
	got, ok := ae.MissingResourceURL()
	if !ok || got != wantURL {
		t.Fatalf("MissingResourceURL() = (%q, %v), want (%q, true) [reason=%s]", got, ok, wantURL, ae.Reason)
	}
}

func assertNoMissingURL(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var ae *schema.AdmissionError
	if !errors.As(err, &ae) {
		t.Fatalf("expected *schema.AdmissionError, got %T: %v", err, err)
	}
	if got, ok := ae.MissingResourceURL(); ok || got != "" {
		t.Fatalf("MissingResourceURL() = (%q, %v), want (\"\", false) [reason=%s]", got, ok, ae.Reason)
	}
}

func TestNewValidatorFromBytesWithOptions_ZeroOptionsAndYAMLRoot(t *testing.T) {
	yamlRoot := []byte("type: object\nrequired:\n  - count\nproperties:\n  count:\n    type: integer\n")
	v, err := schema.NewValidatorFromBytesWithOptions(yamlRoot, schema.CompileOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	res, err := v.Validate(map[string]any{"count": 3})
	if err != nil || !res.Valid {
		t.Fatalf("expected valid, got valid=%v err=%v", res.Valid, err)
	}
	if res.Dialect != "draft-07" || res.DialectSource != "defaulted" {
		t.Fatalf("unexpected dialect: %s (%s)", res.Dialect, res.DialectSource)
	}
	bad, err := v.Validate(map[string]any{"count": "three"})
	if err != nil || bad.Valid {
		t.Fatalf("expected invalid, got valid=%v err=%v", bad.Valid, err)
	}
}

func TestNewValidatorFromBytesWithOptions_TransitiveAndNestedIDMiss(t *testing.T) {
	t.Run("transitive relative miss from second base", func(t *testing.T) {
		root := []byte(`{"$ref":"sub/mid.json#/$defs/item"}`)
		mid := []byte(`{"$defs":{"item":{"$ref":"leaf.json#/$defs/num"}}}`)
		_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/a/root.json",
			Resources: []schema.Resource{
				{URL: "https://example.invalid/a/sub/mid.json", Bytes: mid},
			},
		})
		assertMissingURL(t, err, "https://example.invalid/a/sub/leaf.json")

		// Supplying leaf completes compilation.
		leaf := []byte(`{"$defs":{"num":{"type":"integer"}}}`)
		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/a/root.json",
			Resources: []schema.Resource{
				{URL: "https://example.invalid/a/sub/mid.json", Bytes: mid},
				{URL: "https://example.invalid/a/sub/leaf.json", Bytes: leaf},
			},
		})
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		if res, err := v.Validate(42); err != nil || !res.Valid {
			t.Fatalf("expected 42 valid, got %v %v", res, err)
		}
		if res, err := v.Validate("42"); err != nil || res.Valid {
			t.Fatalf("expected \"42\" invalid, got %v %v", res, err)
		}
	})

	t.Run("nested $id shifts active base", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$defs": {
				"scoped": {
					"$id": "https://other.invalid/ns/sub.json",
					"$ref": "leaf.json#/$defs/str"
				}
			},
			"$ref": "#/$defs/scoped"
		}`)
		_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/root.json",
		})
		assertMissingURL(t, err, "https://other.invalid/ns/leaf.json")

		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/root.json",
			Resources: []schema.Resource{
				{URL: "https://other.invalid/ns/leaf.json", Bytes: []byte(`{"$defs":{"str":{"type":"string"}}}`)},
			},
		})
		if err != nil {
			t.Fatalf("compile failed: %v", err)
		}
		if res, err := v.Validate("ok"); err != nil || !res.Valid {
			t.Fatalf("expected valid, got %v %v", res, err)
		}
	})
}

func TestNewValidatorFromBytesWithOptions_NonMissingErrors(t *testing.T) {
	t.Run("missing local pointer", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"#/definitions/absent"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("missing local anchor", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$schema":"https://json-schema.org/draft/2020-12/schema","$ref":"#missingAnchor"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("literal $ref in examples and instance triggers no resource request", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"type": "object",
			"examples": [{"$ref": "https://example.invalid/never-requested.json"}],
			"properties": {"$ref": {"type": "string"}}
		}`)
		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/root.json",
		})
		if err != nil {
			t.Fatalf("unexpected compile error: %v", err)
		}
		res, err := v.Validate(map[string]any{"$ref": "https://example.invalid/also-never-requested.json"})
		if err != nil || !res.Valid {
			t.Fatalf("expected valid, got %v %v", res, err)
		}
	})

	t.Run("prohibited file URL in ref", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"file:///etc/passwd"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("prohibited json-schema.org URL in ref", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"https://json-schema.org/does-not-exist"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("unsupported dialect", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$schema":"http://json-schema.org/draft-03/schema#","type":"string"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("unknown format", func(t *testing.T) {
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"type":"string","format":"nonexistent-custom-format"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("reserved host with port or trailing dot in ref", func(t *testing.T) {
		for _, ref := range []string{
			"https://json-schema.org:443/absent",
			"https://json-schema.org:8443/absent",
			"https://json-schema.org./absent",
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(
				[]byte(fmt.Sprintf(`{"$ref":%q}`, ref)),
				schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
			)
			assertNoMissingURL(t, err)
		}
	})

	t.Run("malformed query escapes, invalid query/path chars, or malformed opaque in ref", func(t *testing.T) {
		for _, ref := range []string{
			"https://example.invalid/defs.json?x=%ZZ",
			"https://example.invalid/defs.json?x=a b",
			"https://example.invalid/defs.json?x={bad}",
			"https://example.invalid/defs[bad].json",
			"urn:example:%ZZ",
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(
				[]byte(fmt.Sprintf(`{"$ref":%q}`, ref)),
				schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
			)
			assertNoMissingURL(t, err)
		}
	})
}

func TestNewValidatorFromBytesWithOptions_URLNormalizationAndRedaction(t *testing.T) {
	t.Run("uppercase scheme and dot-segments in BaseURL", func(t *testing.T) {
		root := []byte(`{"definitions":{"n":{"type":"integer"}},"$ref":"#/definitions/n"}`)
		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "HTTPS://example.invalid/a/../root.json",
		})
		if err != nil {
			t.Fatalf("unexpected compile error: %v", err)
		}
		if r, err := v.Validate(5); err != nil || !r.Valid {
			t.Fatalf("expected valid, got %v %v", r, err)
		}
		// Absent local pointer under normalized BaseURL must not report missing document.
		_, err = schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"#/definitions/missing"}`),
			schema.CompileOptions{BaseURL: "HTTPS://example.invalid/a/../root.json"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("local pointers work under normalized BaseURL with empty query", func(t *testing.T) {
		root := []byte(`{"definitions":{"n":{"type":"integer"}},"$ref":"#/definitions/n"}`)
		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL: "https://example.invalid/root.json?",
		})
		if err != nil {
			t.Fatalf("unexpected compile error: %v", err)
		}
		if r, err := v.Validate(7); err != nil || !r.Valid {
			t.Fatalf("expected valid, got %v %v", r, err)
		}
		_, err = schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"#/definitions/missing"}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json?"},
		)
		assertNoMissingURL(t, err)
	})

	t.Run("reserved host with port or trailing dot rejected as resource", func(t *testing.T) {
		for _, u := range []string{
			"https://json-schema.org:443/draft/2020-12/schema",
			"https://json-schema.org./draft/2020-12/schema",
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(
				[]byte(`{"type":"string"}`),
				schema.CompileOptions{
					BaseURL:   "https://example.invalid/root.json",
					Resources: []schema.Resource{{URL: u, Bytes: []byte(`{"type":"integer"}`)}},
				},
			)
			assertNoMissingURL(t, err)
		}
	})

	t.Run("sensitive query, userinfo, and fragment redacted from formatted errors", func(t *testing.T) {
		secretRef := "https://alice:topsecret@example.invalid/defs.json?access_token=SUPERSECRET"
		_, err := schema.NewValidatorFromBytesWithOptions(
			[]byte(fmt.Sprintf(`{"$ref":%q}`, secretRef)),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertMissingURL(t, err, secretRef)
		if strings.Contains(err.Error(), "SUPERSECRET") || strings.Contains(err.Error(), "topsecret") {
			t.Fatalf("error text leaked sensitive URI components: %s", err.Error())
		}

		// Missing local pointer under BaseURL with token/userinfo must redact in Error().
		_, ptrErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$ref":"#/definitions/absent"}`),
			schema.CompileOptions{BaseURL: "https://alice:topsecret@example.invalid/root.json?access_token=SUPERSECRET"},
		)
		assertNoMissingURL(t, ptrErr)
		if strings.Contains(ptrErr.Error(), "SUPERSECRET") || strings.Contains(ptrErr.Error(), "topsecret") {
			t.Fatalf("pointer error leaked sensitive URI components: %s", ptrErr.Error())
		}

		// Missing local pointer under IPv6, sub-delim ), ', OmitHost, and URN BaseURLs must redact.
		for _, base := range []string{
			"https://[::1]/root.json?access_token=SUPERSECRET",
			"https://example.invalid/root.json?access_token=SUPER)SECRET",
			"https://example.invalid/root.json?access_token=SUPER'SECRET",
			"custom:/root.json?access_token=SUPERSECRET",
			"urn:example:schema?access_token=SUPERSECRET",
		} {
			_, pErr := schema.NewValidatorFromBytesWithOptions(
				[]byte(`{"$ref":"#/definitions/absent"}`),
				schema.CompileOptions{BaseURL: base},
			)
			assertNoMissingURL(t, pErr)
			if strings.Contains(pErr.Error(), "SECRET") {
				t.Fatalf("pointer error for base %q leaked secret: %s", base, pErr.Error())
			}
		}

		// Nested $id with spaces/angle brackets in query must redact completely in AnchorNotFoundError.
		_, nestedErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{
				"$schema": "https://json-schema.org/draft/2020-12/schema",
				"$defs": {
					"n": {
						"$id": "https://example.invalid/n.json?access_token=SUPER SECRET<TAG>",
						"$ref": "#missingAnchor"
					}
				},
				"$ref": "#/$defs/n"
			}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, nestedErr)
		if strings.Contains(nestedErr.Error(), "SECRET") || strings.Contains(nestedErr.Error(), "TAG") {
			t.Fatalf("nested $id anchor error leaked secret: %s", nestedErr.Error())
		}

		// Single-quoted metaschema $id error and opaque-base relative $ref error must redact secrets.
		_, metaErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{
				"$schema": "https://json-schema.org/draft/2020-12/schema",
				"$defs": {"n": {"$id": "https://example.invalid/n.json?access_token=SUPER SECRET#x"}}
			}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, metaErr)
		if strings.Contains(metaErr.Error(), "SECRET") {
			t.Fatalf("single-quoted metaschema $id error leaked secret: %s", metaErr.Error())
		}

		// Scheme-less relative nested $id carrying query secret must also redact.
		_, relMetaErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{
				"$schema": "https://json-schema.org/draft/2020-12/schema",
				"$defs": {"n": {"$id": "n.json?access_token=RELSECRET#x"}}
			}`),
			schema.CompileOptions{BaseURL: "https://example.invalid/root.json"},
		)
		assertNoMissingURL(t, relMetaErr)
		if strings.Contains(relMetaErr.Error(), "RELSECRET") {
			t.Fatalf("scheme-less nested $id error leaked secret: %s", relMetaErr.Error())
		}

		_, opaqueRelErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$id":"urn:example:n","$ref":"leaf.json"}`),
			schema.CompileOptions{},
		)
		assertNoMissingURL(t, opaqueRelErr)

		_, opaqueQueryRefErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"$id":"urn:example:n?token=BASESECRET","$ref":"leaf.json?access_token=REFSECRET"}`),
			schema.CompileOptions{},
		)
		if opaqueQueryRefErr == nil || strings.Contains(opaqueQueryRefErr.Error(), "BASESECRET") || strings.Contains(opaqueQueryRefErr.Error(), "REFSECRET") {
			t.Fatalf("opaque-base query ref error leaked secret: %v", opaqueQueryRefErr)
		}

		// Nonempty fragment refusal with fragment token must redact fragment/query/userinfo.
		_, fragErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"type":"string"}`),
			schema.CompileOptions{BaseURL: "https://alice:topsecret@example.invalid/doc.json?token=SUPERSECRET#access_token=FRAGSECRET"},
		)
		assertNoMissingURL(t, fragErr)
		if strings.Contains(fragErr.Error(), "SUPERSECRET") || strings.Contains(fragErr.Error(), "topsecret") || strings.Contains(fragErr.Error(), "FRAGSECRET") {
			t.Fatalf("fragment refusal error leaked sensitive URI components: %s", fragErr.Error())
		}

		// Scheme-relative BaseURL with userinfo must redact userinfo.
		_, relErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"type":"string"}`),
			schema.CompileOptions{BaseURL: "//alice:topsecret@example.invalid/doc.json"},
		)
		assertNoMissingURL(t, relErr)
		if strings.Contains(relErr.Error(), "topsecret") {
			t.Fatalf("scheme-relative refusal leaked userinfo: %s", relErr.Error())
		}

		// Invalid JSON resource with sensitive query must redact Location and Error().
		_, badJSONErr := schema.NewValidatorFromBytesWithOptions(
			[]byte(`{"type":"string"}`),
			schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://alice:topsecret@example.invalid/bad.json?token=SUPERSECRET", Bytes: []byte("{invalid")},
				},
			},
		)
		assertNoMissingURL(t, badJSONErr)
		var ae *schema.AdmissionError
		if errors.As(badJSONErr, &ae) {
			if strings.Contains(ae.Location, "SUPERSECRET") || strings.Contains(ae.Location, "topsecret") {
				t.Fatalf("Location leaked sensitive URI components: %s", ae.Location)
			}
		}
		if strings.Contains(badJSONErr.Error(), "SUPERSECRET") || strings.Contains(badJSONErr.Error(), "topsecret") {
			t.Fatalf("invalid JSON error leaked sensitive URI components: %s", badJSONErr.Error())
		}
	})
}

func TestNewValidatorFromBytesWithOptions_RefusalsAndOrderIndependence(t *testing.T) {
	validDoc := []byte(`{"type":"string"}`)
	otherDoc := []byte(`{"type":"integer"}`)

	cases := []struct {
		name string
		root []byte
		opts schema.CompileOptions
	}{
		{
			name: "relative resource URL",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL:   "https://example.invalid/root.json",
				Resources: []schema.Resource{{URL: "defs.json", Bytes: otherDoc}},
			},
		},
		{
			name: "relative base URL",
			root: validDoc,
			opts: schema.CompileOptions{BaseURL: "root.json"},
		},
		{
			name: "nonempty fragment in resource URL",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL:   "https://example.invalid/root.json",
				Resources: []schema.Resource{{URL: "https://example.invalid/defs.json#frag", Bytes: otherDoc}},
			},
		},
		{
			name: "nonempty fragment in base URL",
			root: validDoc,
			opts: schema.CompileOptions{BaseURL: "https://example.invalid/root.json#frag"},
		},
		{
			name: "file URL in base",
			root: validDoc,
			opts: schema.CompileOptions{BaseURL: "file:///tmp/root.json"},
		},
		{
			name: "file URL in resource",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL:   "https://example.invalid/root.json",
				Resources: []schema.Resource{{URL: "file:///tmp/defs.json", Bytes: otherDoc}},
			},
		},
		{
			name: "duplicate resource key forward",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/dup.json", Bytes: validDoc},
					{URL: "https://example.invalid/dup.json", Bytes: otherDoc},
				},
			},
		},
		{
			name: "duplicate resource key reversed",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/dup.json", Bytes: otherDoc},
					{URL: "https://example.invalid/dup.json", Bytes: validDoc},
				},
			},
		},
		{
			name: "duplicate resource key via empty fragment forward",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/dup.json", Bytes: validDoc},
					{URL: "https://example.invalid/dup.json#", Bytes: otherDoc},
				},
			},
		},
		{
			name: "duplicate resource key via empty fragment reversed",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/dup.json#", Bytes: otherDoc},
					{URL: "https://example.invalid/dup.json", Bytes: validDoc},
				},
			},
		},
		{
			name: "root collision with resource",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL:   "https://example.invalid/root.json",
				Resources: []schema.Resource{{URL: "https://example.invalid/root.json", Bytes: otherDoc}},
			},
		},
		{
			name: "root $id conflicts with BaseURL",
			root: []byte(`{"$id":"https://example.invalid/a.json","type":"string"}`),
			opts: schema.CompileOptions{BaseURL: "https://example.invalid/b.json"},
		},
		{
			name: "draft-04 root id conflicts with BaseURL",
			root: []byte(`{"$schema":"http://json-schema.org/draft-04/schema#","id":"https://example.invalid/a.json","type":"string"}`),
			opts: schema.CompileOptions{BaseURL: "https://example.invalid/b.json"},
		},
		{
			name: "resource declared $id conflicts with resource URL",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/a.json", Bytes: []byte(`{"$id":"https://example.invalid/b.json","type":"integer"}`)},
				},
			},
		},
		{
			name: "replace embedded draft resource first",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://json-schema.org/draft/2020-12/schema", Bytes: validDoc},
					{URL: "https://example.invalid/ok.json", Bytes: otherDoc},
				},
			},
		},
		{
			name: "replace embedded draft resource second",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/ok.json", Bytes: otherDoc},
					{URL: "https://json-schema.org/draft/2020-12/schema", Bytes: validDoc},
				},
			},
		},
		{
			name: "YAML bytes rejected for additional resource",
			root: validDoc,
			opts: schema.CompileOptions{
				BaseURL: "https://example.invalid/root.json",
				Resources: []schema.Resource{
					{URL: "https://example.invalid/defs.json", Bytes: []byte("type: integer\n")},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := schema.NewValidatorFromBytesWithOptions(tc.root, tc.opts)
			assertNoMissingURL(t, err)
		})
	}
}

func TestNewValidatorFromBytesWithOptions_NestedAndRelativeIDCollisions(t *testing.T) {
	extraRes := schema.Resource{URL: "https://example.invalid/extra", Bytes: []byte(`{"type":"boolean"}`)}
	bRes := schema.Resource{URL: "https://example.invalid/b", Bytes: []byte(`{"type":"string"}`)}

	t.Run("absolute nested $id shadows admitted resource in both resource orders", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$defs": {
				"local": {
					"$id": "https://example.invalid/b",
					"type": "integer"
				}
			},
			"$ref": "b"
		}`)
		for _, order := range [][]schema.Resource{
			{bRes, extraRes},
			{extraRes, bRes},
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   "https://example.invalid/root",
				Resources: order,
			})
			assertNoMissingURL(t, err)
		}
	})

	t.Run("relative nested $id shadows admitted resource in both resource orders", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$defs": {
				"local": {
					"$id": "b",
					"type": "integer"
				}
			},
			"$ref": "b"
		}`)
		for _, order := range [][]schema.Resource{
			{bRes, extraRes},
			{extraRes, bRes},
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   "https://example.invalid/root",
				Resources: order,
			})
			assertNoMissingURL(t, err)
		}
	})

	t.Run("nested $id in one resource shadows another resource in both orders", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$ref": "a"
		}`)
		aRes := schema.Resource{
			URL: "https://example.invalid/a",
			Bytes: []byte(`{
				"$schema": "https://json-schema.org/draft/2020-12/schema",
				"$defs": {"shadow": {"$id": "b", "type": "integer"}},
				"$ref": "b"
			}`),
		}
		for _, order := range [][]schema.Resource{
			{aRes, bRes},
			{bRes, aRes},
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   "https://example.invalid/root",
				Resources: order,
			})
			assertNoMissingURL(t, err)
		}
	})

	t.Run("nested $id in resource shadows root BaseURL", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"$ref": "a"
		}`)
		aRes := schema.Resource{
			URL: "https://example.invalid/a",
			Bytes: []byte(`{
				"$schema": "https://json-schema.org/draft/2020-12/schema",
				"$defs": {"shadowRoot": {"$id": "https://example.invalid/root", "type": "integer"}},
				"$ref": "https://example.invalid/root"
			}`),
		}
		_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL:   "https://example.invalid/root",
			Resources: []schema.Resource{aRes},
		})
		assertNoMissingURL(t, err)
	})

	t.Run("top-level relative $id on resource conflicts with resource URL in both orders", func(t *testing.T) {
		root := []byte(`{"type":"string"}`)
		relRes := schema.Resource{
			URL:   "https://example.invalid/a",
			Bytes: []byte(`{"$id":"b","type":"integer"}`),
		}
		for _, order := range [][]schema.Resource{
			{relRes, bRes},
			{bRes, relRes},
		} {
			_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   "https://example.invalid/root",
				Resources: order,
			})
			assertNoMissingURL(t, err)
		}
	})

	t.Run("ordinary relative root $id preserved without explicit BaseURL", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			root []byte
		}{
			{"simple", []byte(`{"$id":"widget.json","type":"integer"}`)},
			{"with local $defs", []byte(`{"$schema":"https://json-schema.org/draft/2020-12/schema","$id":"widget.json","$defs":{"n":{"type":"integer"}},"$ref":"#/$defs/n"}`)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				v1, err := schema.NewValidatorFromBytes(tc.root)
				if err != nil {
					t.Fatalf("NewValidatorFromBytes failed: %v", err)
				}
				if r, err := v1.Validate(7); err != nil || !r.Valid {
					t.Fatalf("expected valid, got %v %v", r, err)
				}
				if r, err := v1.Validate("7"); err != nil || r.Valid {
					t.Fatalf("expected invalid, got %v %v", r, err)
				}
				v2, err := schema.NewValidatorFromBytesWithOptions(tc.root, schema.CompileOptions{})
				if err != nil {
					t.Fatalf("NewValidatorFromBytesWithOptions(zero) failed: %v", err)
				}
				if r, err := v2.Validate(7); err != nil || !r.Valid {
					t.Fatalf("expected valid, got %v %v", r, err)
				}
			})
		}
	})

	t.Run("$id inside examples remains inert and does not collide with admitted resource", func(t *testing.T) {
		root := []byte(`{
			"$schema": "https://json-schema.org/draft/2020-12/schema",
			"examples": [{"$id": "https://example.invalid/b"}],
			"$ref": "b"
		}`)
		v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
			BaseURL:   "https://example.invalid/root",
			Resources: []schema.Resource{bRes},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r, err := v.Validate("ok"); err != nil || !r.Valid {
			t.Fatalf("expected string valid from admitted resource b, got %v %v", r, err)
		}
		if r, err := v.Validate(7); err != nil || r.Valid {
			t.Fatalf("expected int invalid from admitted resource b, got %v %v", r, err)
		}
	})
}

func TestNewValidatorFromBytesWithOptions_EmptyFragmentNormalizationAndDraft04(t *testing.T) {
	// Empty fragment on BaseURL matches root $id without fragment, and vice versa.
	root := []byte(`{"$schema":"http://json-schema.org/draft-04/schema#","id":"https://example.invalid/d4/root.json#","$ref":"defs.json#/definitions/n"}`)
	defs := []byte(`{"$schema":"http://json-schema.org/draft-04/schema#","id":"https://example.invalid/d4/defs.json#","definitions":{"n":{"type":"integer"}}}`)
	v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
		BaseURL: "https://example.invalid/d4/root.json",
		Resources: []schema.Resource{
			{URL: "https://example.invalid/d4/defs.json#", Bytes: defs},
		},
	})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if res, err := v.Validate(10); err != nil || !res.Valid {
		t.Fatalf("expected valid, got %v %v", res, err)
	}
	if res, err := v.Validate("10"); err != nil || res.Valid {
		t.Fatalf("expected invalid, got %v %v", res, err)
	}
}

func TestNewValidatorFromBytesWithOptions_MutationIsolationAndConcurrency(t *testing.T) {
	root := []byte(`{"$ref":"defs.json#/definitions/v"}`)
	defs := []byte(`{"definitions":{"v":{"type":"integer"}}}`)
	resSlice := []schema.Resource{
		{URL: "https://example.invalid/mut/defs.json", Bytes: defs},
	}

	v1, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
		BaseURL:   "https://example.invalid/mut/root.json",
		Resources: resSlice,
	})
	if err != nil {
		t.Fatalf("compile v1 failed: %v", err)
	}

	// Mutate caller buffers and slice after construction.
	copy(root, strings.Repeat(" ", len(root)))
	copy(defs, strings.Repeat(" ", len(defs)))
	resSlice[0] = schema.Resource{URL: "https://example.invalid/corrupted.json", Bytes: []byte(`{}`)}

	if res, err := v1.Validate(9); err != nil || !res.Valid {
		t.Fatalf("v1 affected by caller mutation: %v %v", res, err)
	}
	if res, err := v1.Validate("9"); err != nil || res.Valid {
		t.Fatalf("v1 affected by caller mutation: %v %v", res, err)
	}

	// Recompile with changed resource bytes: must not reuse stale semantics.
	v2, err := schema.NewValidatorFromBytesWithOptions(
		[]byte(`{"$ref":"defs.json#/definitions/v"}`),
		schema.CompileOptions{
			BaseURL: "https://example.invalid/mut/root.json",
			Resources: []schema.Resource{
				{URL: "https://example.invalid/mut/defs.json", Bytes: []byte(`{"definitions":{"v":{"type":"string"}}}`)},
			},
		},
	)
	if err != nil {
		t.Fatalf("compile v2 failed: %v", err)
	}
	if res, err := v2.Validate("hello"); err != nil || !res.Valid {
		t.Fatalf("v2 expected string valid: %v %v", res, err)
	}
	if res, err := v2.Validate(9); err != nil || res.Valid {
		t.Fatalf("v2 expected int invalid: %v %v", res, err)
	}
	// v1 must still accept int and reject string.
	if res, err := v1.Validate(9); err != nil || !res.Valid {
		t.Fatalf("v1 polluted by v2: %v %v", res, err)
	}

	// Recompile with changed BaseURL: different relative resolution.
	v3, err := schema.NewValidatorFromBytesWithOptions(
		[]byte(`{"$ref":"defs.json#/definitions/v"}`),
		schema.CompileOptions{
			BaseURL: "https://example.invalid/other-base/root.json",
			Resources: []schema.Resource{
				{URL: "https://example.invalid/other-base/defs.json", Bytes: []byte(`{"definitions":{"v":{"type":"boolean"}}}`)},
			},
		},
	)
	if err != nil {
		t.Fatalf("compile v3 failed: %v", err)
	}
	if res, err := v3.Validate(true); err != nil || !res.Valid {
		t.Fatalf("v3 expected bool valid: %v %v", res, err)
	}
	if res, err := v3.Validate(9); err != nil || res.Valid {
		t.Fatalf("v3 expected int invalid: %v %v", res, err)
	}

	// Concurrent independent compilations under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			typ := "integer"
			var goodVal any = i
			var badVal any = "nope"
			if i%2 == 1 {
				typ = "string"
				goodVal = fmt.Sprintf("val-%d", i)
				badVal = i
			}
			base := fmt.Sprintf("https://example.invalid/conc/%d/root.json", i)
			defURL := fmt.Sprintf("https://example.invalid/conc/%d/defs.json", i)
			v, err := schema.NewValidatorFromBytesWithOptions(
				[]byte(`{"$ref":"defs.json#/definitions/v"}`),
				schema.CompileOptions{
					BaseURL:   base,
					Resources: []schema.Resource{{URL: defURL, Bytes: []byte(fmt.Sprintf(`{"definitions":{"v":{"type":%q}}}`, typ))}},
				},
			)
			if err != nil {
				errs <- err
				return
			}
			if r, err := v.Validate(goodVal); err != nil || !r.Valid {
				errs <- fmt.Errorf("goroutine %d goodVal failed: %v %v", i, r, err)
				return
			}
			if r, err := v.Validate(badVal); err != nil || r.Valid {
				errs <- fmt.Errorf("goroutine %d badVal passed: %v %v", i, r, err)
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

type tripwireTransport struct {
	t *testing.T
}

func (tr tripwireTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.t.Errorf("unexpected outbound HTTP request: %s %s", req.Method, req.URL.String())
	return nil, errors.New("offline tripwire: network access forbidden")
}

func TestNewValidatorFromBytesWithOptions_AllFiveDraftsOfflineTripwire(t *testing.T) {
	origTransport := http.DefaultTransport
	http.DefaultTransport = tripwireTransport{t: t}
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	drafts := []struct {
		name   string
		schema string
	}{
		{"draft-04", "http://json-schema.org/draft-04/schema#"},
		{"draft-06", "http://json-schema.org/draft-06/schema#"},
		{"draft-07", "http://json-schema.org/draft-07/schema#"},
		{"2019-09", "https://json-schema.org/draft/2019-09/schema"},
		{"2020-12", "https://json-schema.org/draft/2020-12/schema"},
	}

	for _, d := range drafts {
		t.Run(d.name, func(t *testing.T) {
			root := []byte(fmt.Sprintf(`{"$schema":%q,"$ref":"defs.json#/definitions/count"}`, d.schema))
			defs := []byte(fmt.Sprintf(`{"$schema":%q,"definitions":{"count":{"type":"integer"}}}`, d.schema))
			base := fmt.Sprintf("https://example.invalid/offline/%s/root.json", d.name)
			defURL := fmt.Sprintf("https://example.invalid/offline/%s/defs.json", d.name)

			// Absent HTTPS reference fails offline with typed miss.
			_, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{BaseURL: base})
			assertMissingURL(t, err, defURL)

			// Admitted reference compiles and validates offline.
			v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   base,
				Resources: []schema.Resource{{URL: defURL, Bytes: defs}},
			})
			if err != nil {
				t.Fatalf("draft %s compile failed: %v", d.name, err)
			}
			if r, err := v.Validate(7); err != nil || !r.Valid {
				t.Fatalf("draft %s expected valid: %v %v", d.name, r, err)
			}
			if r, err := v.Validate("7"); err != nil || r.Valid {
				t.Fatalf("draft %s expected invalid: %v %v", d.name, r, err)
			}
		})
	}
}

func makePaddedResource(id string, padBytes int) []byte {
	var b bytes.Buffer
	b.WriteString(`{"$id":"`)
	b.WriteString(id)
	b.WriteString(`","definitions":{"count":{"type":"integer"},"unused":{"type":"string","description":"`)
	b.WriteString(strings.Repeat("x", padBytes))
	b.WriteString(`"}}}`)
	return b.Bytes()
}

func BenchmarkValidate_ReusableOptions_vs_IDIndex(b *testing.B) {
	sizes := []struct {
		name string
		pad  int
	}{
		{"small", 64},
		{"1MiB", 1 << 20},
	}

	for _, sz := range sizes {
		defURL := fmt.Sprintf("https://example.invalid/bench/%s/defs.json", sz.name)
		root := []byte(fmt.Sprintf(`{"$ref":"%s#/definitions/count"}`, defURL))
		defs := makePaddedResource(defURL, sz.pad)

		b.Run("Options/"+sz.name, func(b *testing.B) {
			v, err := schema.NewValidatorFromBytesWithOptions(root, schema.CompileOptions{
				BaseURL:   fmt.Sprintf("https://example.invalid/bench/%s/root.json", sz.name),
				Resources: []schema.Resource{{URL: defURL, Bytes: defs}},
			})
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := v.Validate(7)
				if err != nil || !res.Valid {
					b.Fatalf("unexpected result: %v %v", res, err)
				}
			}
		})

		b.Run("IDIndex/"+sz.name, func(b *testing.B) {
			dir := b.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "defs.json"), defs, 0o600); err != nil {
				b.Fatal(err)
			}
			idx, err := schema.BuildIDIndexFromRefDirs([]string{dir})
			if err != nil {
				b.Fatal(err)
			}
			// Warm the compile cache before timing.
			if res, err := schema.ValidateFromBytesWithIDIndex(root, 7, idx); err != nil || !res.Valid {
				b.Fatalf("warmup failed: %v %v", res, err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				res, err := schema.ValidateFromBytesWithIDIndex(root, 7, idx)
				if err != nil || !res.Valid {
					b.Fatalf("unexpected result: %v %v", res, err)
				}
			}
		})
	}
}
