package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/fulmenhq/goneat/internal/assets"
	"github.com/fulmenhq/goneat/pkg/logger"
	"github.com/fulmenhq/goneat/pkg/versioning"
	"gopkg.in/yaml.v3"
)

// ManagedBinary represents a tool binary installed in the goneat managed bin directory.
type ManagedBinary struct {
	Path    string
	Version string
}

// ResolveOptions configures how binary resolution works.
type ResolveOptions struct {
	// EnvOverride specifies an environment variable name to check for explicit override
	// e.g., "GONEAT_TOOL_SYFT" would check the GONEAT_TOOL_SYFT environment variable
	EnvOverride string
	// AllowPath determines if PATH fallback is allowed when managed binary not found
	AllowPath bool
	// MinimumVersion optionally enforces a strict semver floor across env overrides,
	// managed binaries, and PATH candidates. Any candidate with an invalid, undetectable,
	// or below-minimum version fails closed.
	MinimumVersion string
	// VersionDetector optionally detects a binary's version when MinimumVersion is set.
	// When nil, a default `<binary> version` / `--version` probe (requiring exit 0) is used.
	VersionDetector func(binaryPath string) (string, error)
}

func isValidSemver(v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	_, err := versioning.Compare(versioning.SchemeSemverFull, v, v)
	return err == nil
}

// parseBinaryVersionOutput strictly extracts a complete semantic version from
// tool version output without substring truncation.
// Supported shapes:
//   - JSON object with a "version" string field
//   - Key-value lines containing an authoritative "Version: <semver>" line
//   - Single-line output containing a single complete semver token
//
// Malformed tokens (e.g., "1.57.2--", "1.57.2-", "1.57.2.1") and ambiguous
// outputs are rejected.
func parseBinaryVersionOutput(output string) (string, error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return "", fmt.Errorf("empty version output")
	}

	// 1. JSON output (e.g. `{"version":"1.57.2"}`) — reject duplicate or non-string version keys
	if strings.HasPrefix(trimmed, "{") {
		return parseStrictJSONVersion(trimmed)
	}

	// 2. Structured key-value output with an authoritative "Version:" line (syft, grype, etc.)
	lines := strings.Split(trimmed, "\n")
	var foundVersionField string
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "version:") {
			val := strings.TrimSpace(line[len("version:"):])
			if val == "" || strings.ContainsAny(val, " \t") || !isValidSemver(val) {
				return "", fmt.Errorf("invalid semver in Version field: %q", val)
			}
			if foundVersionField != "" && foundVersionField != val {
				return "", fmt.Errorf("ambiguous Version fields: %q and %q", foundVersionField, val)
			}
			foundVersionField = val
		}
	}
	if foundVersionField != "" {
		return foundVersionField, nil
	}

	// 3. Fallback: single non-empty line containing exactly one complete version token
	var nonEmpty []string
	for _, rawLine := range lines {
		if s := strings.TrimSpace(rawLine); s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	if len(nonEmpty) != 1 {
		return "", fmt.Errorf("unable to identify authoritative version in multi-line output")
	}

	var matched string
	for _, rawTok := range strings.Fields(nonEmpty[0]) {
		tok := strings.TrimRight(rawTok, ",;)")
		tok = strings.TrimLeft(tok, "(")
		if tok == "" {
			continue
		}
		if looksVersionLike(tok) {
			if !isValidSemver(tok) {
				return "", fmt.Errorf("malformed version token %q", tok)
			}
			if matched != "" && matched != tok {
				return "", fmt.Errorf("ambiguous version tokens %q and %q", matched, tok)
			}
			matched = tok
		}
	}
	if matched == "" {
		return "", fmt.Errorf("no valid semver token found in %q", nonEmpty[0])
	}
	return matched, nil
}

func parseStrictJSONVersion(trimmed string) (string, error) {
	dec := json.NewDecoder(strings.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("invalid version JSON: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return "", fmt.Errorf("invalid version JSON: expected object")
	}

	var (
		found   bool
		version string
	)
	for dec.More() {
		keyTok, keyErr := dec.Token()
		if keyErr != nil {
			return "", fmt.Errorf("invalid version JSON key: %w", keyErr)
		}
		key, ok := keyTok.(string)
		if !ok {
			return "", fmt.Errorf("invalid version JSON key type")
		}
		var raw json.RawMessage
		if decErr := dec.Decode(&raw); decErr != nil {
			return "", fmt.Errorf("invalid version JSON value for %q: %w", key, decErr)
		}
		if strings.EqualFold(key, "version") {
			if found {
				return "", fmt.Errorf("ambiguous duplicate version field in JSON")
			}
			rawTrimmed := bytes.TrimSpace(raw)
			if len(rawTrimmed) == 0 || rawTrimmed[0] != '"' {
				return "", fmt.Errorf("version field in JSON must be a string")
			}
			var v string
			if err := json.Unmarshal(rawTrimmed, &v); err != nil {
				return "", fmt.Errorf("invalid version string in JSON: %w", err)
			}
			v = strings.TrimSpace(v)
			if !isValidSemver(v) {
				return "", fmt.Errorf("invalid semver in JSON version field: %q", v)
			}
			found = true
			version = v
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return "", fmt.Errorf("invalid version JSON closing token: %w", err)
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return "", fmt.Errorf("invalid version JSON: expected closing brace")
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("invalid version JSON: trailing data after object")
	}
	if !found {
		return "", fmt.Errorf("missing version field in JSON")
	}
	return version, nil
}

func looksVersionLike(tok string) bool {
	s := tok
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if len(s) == 0 || s[0] < '0' || s[0] > '9' {
		return false
	}
	return strings.Contains(s, ".")
}

// FindManagedBinaries returns all accessible managed binaries for toolName under
// ~/.goneat/tools/bin/<tool>@<version>/<binary>, sorted with valid semver versions
// descending first, followed by non-semver directory names in descending lexical order.
func FindManagedBinaries(toolName string) ([]ManagedBinary, error) {
	binDir, err := GetBinDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return nil, err
	}
	binaryName := toolName
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	prefix := toolName + "@"
	var candidates []ManagedBinary
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		version := strings.TrimPrefix(entry.Name(), prefix)
		binaryPath := filepath.Join(binDir, entry.Name(), binaryName)
		if _, statErr := os.Stat(binaryPath); statErr == nil { // #nosec G703 - binDir from GetBinDir() (GONEAT_HOME by design); entry from os.ReadDir
			candidates = append(candidates, ManagedBinary{
				Path:    binaryPath,
				Version: version,
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		iValid := isValidSemver(candidates[i].Version)
		jValid := isValidSemver(candidates[j].Version)
		if iValid != jValid {
			return iValid
		}
		if iValid && jValid {
			cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, candidates[i].Version, candidates[j].Version)
			if cmpErr == nil && cmp != versioning.ComparisonEqual {
				return cmp == versioning.ComparisonGreater
			}
		}
		return candidates[i].Version > candidates[j].Version
	})
	return candidates, nil
}

func verifyBinaryMeetsMinimum(binaryPath, minVersion string, detector func(string) (string, error)) (string, error) {
	if detector == nil {
		detector = detectBinaryVersionDefault
	}
	actual, err := detector(binaryPath)
	if err != nil {
		return "", fmt.Errorf("version detection failed for %s: %w", binaryPath, err)
	}
	actual = strings.TrimSpace(actual)
	if actual == "" {
		return "", fmt.Errorf("unable to determine version for %s", binaryPath)
	}
	cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, actual, minVersion)
	if cmpErr != nil {
		return "", fmt.Errorf("invalid detected version %q for %s: %w", actual, binaryPath, cmpErr)
	}
	if cmp == versioning.ComparisonLess {
		return actual, fmt.Errorf("version %s is below minimum %s", actual, minVersion)
	}
	return actual, nil
}

// ResolveBinary finds the path to a tool binary following the resolution order:
// 1. Environment variable override (if specified)
// 2. Managed binary directory (~/.goneat/tools/bin/<tool>@<version>/), highest semver meeting MinimumVersion
// 3. PATH fallback (if AllowPath is true), version-checked when MinimumVersion is set
//
// When MinimumVersion is non-empty, resolution fails closed on invalid minimum versions,
// undetectable/unparseable binary versions, or below-minimum binaries across all three tiers.
func ResolveBinary(toolName string, opts ResolveOptions) (string, error) {
	minVersion := strings.TrimSpace(opts.MinimumVersion)
	if minVersion != "" && !isValidSemver(minVersion) {
		return "", fmt.Errorf("invalid minimum_version %q for tool %s", minVersion, toolName)
	}

	logger.Debug("starting binary resolution",
		logger.String("tool", toolName),
		logger.String("env_override", opts.EnvOverride),
		logger.Bool("allow_path", opts.AllowPath),
		logger.String("minimum_version", minVersion))

	// 1. Check environment variable override
	if opts.EnvOverride != "" {
		if overridePath := os.Getenv(opts.EnvOverride); overridePath != "" {
			logger.Debug("checking env override", logger.String("env_var", opts.EnvOverride), logger.String("path", overridePath))
			if _, err := os.Stat(overridePath); err == nil { // #nosec G703 - overridePath from env var opts.EnvOverride; env-based path overrides are by design
				if minVersion != "" {
					actual, verr := verifyBinaryMeetsMinimum(overridePath, minVersion, opts.VersionDetector)
					if verr != nil {
						return "", fmt.Errorf("tool %s from %s (%s) does not meet minimum version %s: %w",
							toolName, opts.EnvOverride, overridePath, minVersion, verr)
					}
					logger.Debug("resolution successful: env override", logger.String("path", overridePath), logger.String("version", actual))
					return overridePath, nil
				}
				logger.Debug("resolution successful: env override", logger.String("path", overridePath))
				return overridePath, nil
			}
			logger.Debug("env override path invalid", logger.String("path", overridePath))
		} else {
			logger.Debug("no env override set", logger.String("env_var", opts.EnvOverride))
		}
	} else {
		logger.Debug("no env override configured for tool", logger.String("tool", toolName))
	}

	var skippedManaged []string

	// 2. Check managed binary directory (highest valid semver first)
	candidates, err := FindManagedBinaries(toolName)
	if err != nil {
		logger.Debug("failed to scan managed bin directory, skipping managed check", logger.String("error", err.Error()))
	} else {
		for _, candidate := range candidates {
			if minVersion != "" {
				cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, candidate.Version, minVersion)
				if cmpErr != nil {
					logger.Warn(fmt.Sprintf("skipping managed %s@%s at %s (invalid semver directory label; minimum %s)", toolName, candidate.Version, candidate.Path, minVersion))
					skippedManaged = append(skippedManaged, fmt.Sprintf("%s@%s (invalid version)", toolName, candidate.Version))
					continue
				}
				if cmp == versioning.ComparisonLess {
					logger.Warn(fmt.Sprintf("skipping stale managed %s@%s at %s (below minimum %s)", toolName, candidate.Version, candidate.Path, minVersion))
					skippedManaged = append(skippedManaged, fmt.Sprintf("%s@%s (%s)", toolName, candidate.Version, candidate.Path))
					continue
				}
				actual, verr := verifyBinaryMeetsMinimum(candidate.Path, minVersion, opts.VersionDetector)
				if verr != nil {
					logger.Warn(fmt.Sprintf("skipping managed %s@%s at %s (%v)", toolName, candidate.Version, candidate.Path, verr))
					skippedManaged = append(skippedManaged, fmt.Sprintf("%s@%s (%v)", toolName, candidate.Version, verr))
					continue
				}
				logger.Debug("resolution successful: managed binary", logger.String("path", candidate.Path), logger.String("version", actual))
				return candidate.Path, nil
			}
			logger.Debug("resolution successful: managed binary", logger.String("path", candidate.Path), logger.String("version", candidate.Version))
			return candidate.Path, nil
		}
		logger.Debug("no qualifying managed binaries found", logger.String("tool", toolName))
	}

	var pathRejected string

	// 3. PATH fallback (if allowed)
	if opts.AllowPath {
		logger.Debug("checking PATH fallback", logger.String("tool", toolName))
		pathBinary, err := exec.LookPath(toolName)
		if err == nil {
			if minVersion != "" {
				actual, verr := verifyBinaryMeetsMinimum(pathBinary, minVersion, opts.VersionDetector)
				if verr != nil {
					logger.Warn(fmt.Sprintf("skipping PATH %s at %s (%v)", toolName, pathBinary, verr))
					pathRejected = fmt.Sprintf("PATH %s (%s): %v", toolName, pathBinary, verr)
				} else {
					logger.Debug("resolution successful: PATH fallback", logger.String("path", pathBinary), logger.String("version", actual))
					return pathBinary, nil
				}
			} else {
				logger.Debug("resolution successful: PATH fallback", logger.String("path", pathBinary))
				return pathBinary, nil
			}
		} else {
			logger.Debug("PATH fallback failed", logger.String("tool", toolName))
		}
	} else {
		logger.Debug("PATH fallback disabled", logger.String("tool", toolName))
	}

	// If candidates were found but all failed minimum_version enforcement, report an actionable floor error.
	if minVersion != "" && (len(skippedManaged) > 0 || pathRejected != "") {
		var details []string
		if len(skippedManaged) > 0 {
			details = append(details, fmt.Sprintf("skipped managed %s", strings.Join(skippedManaged, ", ")))
		}
		if pathRejected != "" {
			details = append(details, pathRejected)
		}
		return "", fmt.Errorf("tool %s requires minimum version %s (%s); upgrade %s or run 'goneat doctor tools --scope sbom --install'",
			toolName, minVersion, strings.Join(details, "; "), toolName)
	}

	// No binary found - construct helpful error message
	logger.Debug("resolution failed: no binary found", logger.String("tool", toolName))
	var suggestions []string
	if opts.EnvOverride != "" {
		suggestions = append(suggestions, fmt.Sprintf("set %s=/path/to/%s", opts.EnvOverride, toolName))
	}
	suggestions = append(suggestions, fmt.Sprintf("run 'goneat doctor tools --scope sbom --install' to install managed %s", toolName))
	if opts.AllowPath {
		suggestions = append(suggestions, fmt.Sprintf("install %s and ensure it's in your PATH", toolName))
	}

	return "", fmt.Errorf("tool %s not found: %s", toolName, strings.Join(suggestions, " or "))
}

func detectBinaryVersionDefault(binaryPath string) (string, error) {
	var lastErr error
	for _, arg := range []string{"version", "--version"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		out, err := exec.CommandContext(ctx, binaryPath, arg).Output() // #nosec G204,G702 - binaryPath validated via env override/managed dir/LookPath; arg is constant
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		version, parseErr := parseBinaryVersionOutput(string(out))
		if parseErr != nil {
			lastErr = parseErr
			continue
		}
		return version, nil
	}
	if lastErr != nil {
		return "", fmt.Errorf("version probe failed for %s: %w", binaryPath, lastErr)
	}
	return "", fmt.Errorf("version probe failed for %s", binaryPath)
}

func findToolsConfigPath() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to resolve working directory: %w", err)
	}
	for {
		candidate := filepath.Join(dir, ".goneat", "tools.yaml")
		_, lstatErr := os.Lstat(candidate)
		if lstatErr == nil {
			info, statErr := os.Stat(candidate)
			if statErr != nil {
				return "", fmt.Errorf("invalid tools config at %s: %w", candidate, statErr)
			}
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("tools config at %s is not a regular file", candidate)
			}
			return candidate, nil
		} else if !os.IsNotExist(lstatErr) {
			return "", fmt.Errorf("failed to stat %s: %w", candidate, lstatErr)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

func decodeSingleYAML(data []byte, out interface{}) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(out); err != nil {
		return err
	}
	var extra interface{}
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("multiple YAML documents are not allowed")
		}
		return fmt.Errorf("trailing YAML document error: %w", err)
	}
	return nil
}

// MinimumVersionForTool returns the configured minimum_version for toolName from
// the nearest ancestor .goneat/tools.yaml if present, falling back to embedded
// foundation defaults when no repository config defines the tool.
// Read, schema, multi-document, or policy errors fail closed and are returned.
func MinimumVersionForTool(toolName string) (string, error) {
	// 1. Repository .goneat/tools.yaml (walking up from cwd)
	cfgPath, err := findToolsConfigPath()
	if err != nil {
		return "", err
	}
	if cfgPath != "" {
		data, readErr := os.ReadFile(cfgPath) // #nosec G304 - discovered .goneat/tools.yaml in repository ancestry
		if readErr != nil {
			return "", fmt.Errorf("failed to read %s: %w", cfgPath, readErr)
		}
		if valErr := ValidateBytes(data); valErr != nil {
			return "", fmt.Errorf("invalid tools config %s: %w", cfgPath, valErr)
		}
		var cfg Config
		if parseErr := decodeSingleYAML(data, &cfg); parseErr != nil {
			return "", fmt.Errorf("failed to parse %s: %w", cfgPath, parseErr)
		}
		if t, ok := cfg.GetTool(toolName); ok {
			policy, polErr := t.VersionPolicy()
			if polErr != nil {
				return "", fmt.Errorf("invalid version policy for %s in %s: %w", toolName, cfgPath, polErr)
			}
			return policy.MinimumVersion, nil
		}
	}

	// 2. Embedded foundation defaults
	configFS := assets.GetConfigFS()
	data, err := fs.ReadFile(configFS, "config/tools/foundation-tools-defaults.yaml")
	if err != nil {
		return "", fmt.Errorf("failed to read embedded foundation-tools-defaults.yaml: %w", err)
	}
	var defaults struct {
		FoundationTools []Tool `yaml:"foundation_tools"`
		GoTools         []Tool `yaml:"go_tools"`
		RustTools       []Tool `yaml:"rust_tools"`
		PythonTools     []Tool `yaml:"python_tools"`
		TypeScriptTools []Tool `yaml:"typescript_tools"`
		SecurityTools   []Tool `yaml:"security_tools"`
		SBOMTools       []Tool `yaml:"sbom_tools"`
		CICDTools       []Tool `yaml:"cicd_tools"`
	}
	if err := decodeSingleYAML(data, &defaults); err != nil {
		return "", fmt.Errorf("failed to parse embedded foundation-tools-defaults.yaml: %w", err)
	}
	allGroups := [][]Tool{
		defaults.FoundationTools,
		defaults.GoTools,
		defaults.RustTools,
		defaults.PythonTools,
		defaults.TypeScriptTools,
		defaults.SecurityTools,
		defaults.SBOMTools,
		defaults.CICDTools,
	}
	for _, group := range allGroups {
		for _, t := range group {
			if t.Name == toolName {
				policy, polErr := t.VersionPolicy()
				if polErr != nil {
					return "", fmt.Errorf("invalid embedded version policy for %s: %w", toolName, polErr)
				}
				return policy.MinimumVersion, nil
			}
		}
	}
	return "", nil
}
