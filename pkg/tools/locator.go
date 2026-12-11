package tools

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	// MinimumVersion optionally enforces a semver floor. Managed candidates below this
	// version are skipped (with a warning) and PATH candidates below this version are rejected.
	MinimumVersion string
	// VersionDetector optionally detects a binary's version for PATH / env override checks
	// when MinimumVersion is set. When nil, a default `<binary> version` probe is used.
	VersionDetector func(binaryPath string) (string, error)
}

var semverExtractPattern = regexp.MustCompile(`\b(?:v)?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)\b`)

// FindManagedBinaries returns all accessible managed binaries for toolName under
// ~/.goneat/tools/bin/<tool>@<version>/<binary>, sorted from highest semver to lowest.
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
		if _, statErr := os.Stat(binaryPath); statErr == nil {
			candidates = append(candidates, ManagedBinary{
				Path:    binaryPath,
				Version: version,
			})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, candidates[i].Version, candidates[j].Version)
		if cmpErr == nil && cmp != versioning.ComparisonEqual {
			return cmp == versioning.ComparisonGreater
		}
		return candidates[i].Version > candidates[j].Version
	})
	return candidates, nil
}

// ResolveBinary finds the path to a tool binary following the resolution order:
// 1. Environment variable override (if specified)
// 2. Managed binary directory (~/.goneat/tools/bin/<tool>@<version>/), highest semver meeting MinimumVersion
// 3. PATH fallback (if AllowPath is true), version-checked when MinimumVersion is set
//
// Returns the full path to the binary and any error encountered.
func ResolveBinary(toolName string, opts ResolveOptions) (string, error) {
	minVersion := strings.TrimSpace(opts.MinimumVersion)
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

	// 2. Check managed binary directory (highest semver first)
	candidates, err := FindManagedBinaries(toolName)
	if err != nil {
		logger.Debug("failed to scan managed bin directory, skipping managed check", logger.String("error", err.Error()))
	} else {
		for _, candidate := range candidates {
			if minVersion != "" {
				cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, candidate.Version, minVersion)
				if cmpErr == nil && cmp == versioning.ComparisonLess {
					logger.Warn(fmt.Sprintf("skipping stale managed %s@%s at %s (below minimum %s)", toolName, candidate.Version, candidate.Path, minVersion))
					skippedManaged = append(skippedManaged, fmt.Sprintf("%s@%s (%s)", toolName, candidate.Version, candidate.Path))
					continue
				}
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
				detector := opts.VersionDetector
				if detector == nil {
					detector = detectBinaryVersionDefault
				}
				if actual, detErr := detector(pathBinary); detErr == nil && actual != "" {
					cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, actual, minVersion)
					if cmpErr == nil && cmp == versioning.ComparisonLess {
						logger.Warn(fmt.Sprintf("skipping PATH %s version %s at %s (below minimum %s)", toolName, actual, pathBinary, minVersion))
						pathRejected = fmt.Sprintf("PATH %s (%s) is version %s", toolName, pathBinary, actual)
					} else {
						logger.Debug("resolution successful: PATH fallback", logger.String("path", pathBinary), logger.String("version", actual))
						return pathBinary, nil
					}
				} else {
					logger.Debug("PATH fallback version undetected, allowing binary", logger.String("path", pathBinary))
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

	// If candidates were found but all were below minimum_version, report an actionable floor error.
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binaryPath, "version").CombinedOutput() // #nosec G204 - binaryPath resolved via LookPath
	if err != nil && len(out) == 0 {
		out, err = exec.CommandContext(ctx, binaryPath, "--version").CombinedOutput() // #nosec G204 - binaryPath resolved via LookPath
		if err != nil && len(out) == 0 {
			return "", err
		}
	}
	match := semverExtractPattern.FindStringSubmatch(string(out))
	if len(match) >= 2 {
		return match[1], nil
	}
	return "", nil
}

// MinimumVersionForTool returns the configured minimum_version for toolName from
// .goneat/tools.yaml if present, falling back to embedded foundation defaults.
func MinimumVersionForTool(toolName string) string {
	// 1. Repository .goneat/tools.yaml (if present)
	if data, err := os.ReadFile(filepath.Join(".goneat", "tools.yaml")); err == nil {
		if cfg, parseErr := ParseConfig(data); parseErr == nil {
			if t, ok := cfg.GetTool(toolName); ok {
				if v := strings.TrimSpace(t.MinimumVersion); v != "" {
					return v
				}
				if v := strings.TrimSpace(t.MinVersion); v != "" {
					return v
				}
			}
		}
	}

	// 2. Embedded foundation defaults
	configFS := assets.GetConfigFS()
	data, err := fs.ReadFile(configFS, "config/tools/foundation-tools-defaults.yaml")
	if err != nil {
		return ""
	}
	var defaults struct {
		CoreTools   []Tool `yaml:"core_tools"`
		GoTools     []Tool `yaml:"go_tools"`
		PythonTools []Tool `yaml:"python_tools"`
		JSTools     []Tool `yaml:"js_tools"`
		RustTools   []Tool `yaml:"rust_tools"`
		SBOMTools   []Tool `yaml:"sbom_tools"`
		CICDTools   []Tool `yaml:"cicd_tools"`
	}
	if err := yaml.Unmarshal(data, &defaults); err != nil {
		return ""
	}
	allGroups := [][]Tool{
		defaults.CoreTools,
		defaults.GoTools,
		defaults.PythonTools,
		defaults.JSTools,
		defaults.RustTools,
		defaults.SBOMTools,
		defaults.CICDTools,
	}
	for _, group := range allGroups {
		for _, t := range group {
			if t.Name == toolName {
				if v := strings.TrimSpace(t.MinimumVersion); v != "" {
					return v
				}
				if v := strings.TrimSpace(t.MinVersion); v != "" {
					return v
				}
			}
		}
	}
	return ""
}
