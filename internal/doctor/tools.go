package doctor

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/fulmenhq/goneat/pkg/logger"
	"github.com/fulmenhq/goneat/pkg/tools"
	"github.com/fulmenhq/goneat/pkg/versioning"
)

// Tool represents an external tool that doctor can check/install
type Tool struct {
	Name           string // canonical name, e.g., "gosec"
	Kind           string // "go" | "bundled-go" | "system"
	InstallPackage string // for Kind=="go", the go install package path with @latest
	VersionArgs    []string
	CheckArgs      []string
	VersionPolicy  versioning.Policy
	// System tool specific fields
	Description        string                   // human-readable description of the tool's purpose
	Platforms          []string                 // supported platforms: "darwin", "linux", "windows", "*" for all
	InstallMethods     map[string]InstallMethod // platform-specific installation methods
	InstallCommands    map[string]string        // installer commands keyed by platform/installer keyword
	InstallerPriority  map[string][]string      // preferred installer order per platform
	Advisory           map[string]bool          // explicit report-only policy per platform
	DetectCommand      string                   // raw detect command from configuration
	Artifacts          *tools.ArtifactManifest  // artifact-based installation with SHA256 verification
	Cooling            *tools.CoolingConfig     // optional tool-specific cooling policy override
	RecommendedVersion string                   // recommended version for metadata fetching
}

// InstallMethod represents a platform-specific installation method
type InstallMethod struct {
	Detector     func() (version string, found bool) // function to detect if tool is installed
	Installer    func() error                        // function to install the tool
	Instructions string                              // human-readable installation instructions
}

// GetEffectiveCoolingConfig returns the effective cooling configuration for this tool
// It loads global config, merges with tool-specific overrides, and respects --no-cooling flag
func (t *Tool) GetEffectiveCoolingConfig(disableCooling bool) (*tools.CoolingConfig, error) {
	if disableCooling {
		return &tools.CoolingConfig{Enabled: false}, nil
	}

	globalCooling, err := tools.LoadGlobalCoolingConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load global cooling config: %w", err)
	}

	return tools.MergeCoolingConfig(globalCooling, t.Cooling), nil
}

type installerKind string

const (
	installerBun          installerKind = "bun"
	installerMise         installerKind = "mise"
	installerBrew         installerKind = "brew"
	installerScoop        installerKind = "scoop"
	installerWinget       installerKind = "winget"
	installerPacman       installerKind = "pacman"
	installerAptGet       installerKind = "apt-get"
	installerDnf          installerKind = "dnf"
	installerYum          installerKind = "yum"
	installerGoInstall    installerKind = "go-install"
	installerCargoInstall installerKind = "cargo-install"
	installerManual       installerKind = "manual"
)

var installerKindLookup = map[string]installerKind{
	"bun":           installerBun,
	"mise":          installerMise,
	"brew":          installerBrew,
	"scoop":         installerScoop,
	"winget":        installerWinget,
	"pacman":        installerPacman,
	"apt":           installerAptGet,
	"apt-get":       installerAptGet,
	"dnf":           installerDnf,
	"yum":           installerYum,
	"go-install":    installerGoInstall,
	"cargo-install": installerCargoInstall,
	"manual":        installerManual,
}

type installerExec func(command string) (output string, exitCode int, err error)
type installerAvail func(kind installerKind) bool

var defaultInstallerPriority = map[string][]installerKind{
	"darwin":  {installerMise, installerBrew},
	"linux":   {installerMise, installerPacman, installerAptGet, installerDnf, installerYum},
	"windows": {installerScoop, installerWinget},
}

const packageManagerDocPath = "docs/user-guide/bootstrap/package-managers.md"

type installerAttempt struct {
	kind         installerKind
	command      string
	available    bool
	instructions string
}

// Status represents the result of a tool check or install attempt
type Status struct {
	Name             string
	Present          bool
	Version          string
	Installed        bool
	Instructions     string
	Error            error
	PolicyEvaluation *versioning.Evaluation
	PolicyError      error
}

// REMOVED in v0.3.7: Hardcoded tool functions deleted
// These functions (KnownSecurityTools, KnownFormatTools, KnownInfrastructureTools,
// KnownAllTools, GetToolByName) were causing CI blocker by forcing sudo-requiring
// tools into runtime configuration.
//
// Replacement: Use `goneat doctor tools init` to seed .goneat/tools.yaml with
// language-specific defaults from foundation-tools-defaults.yaml.
//
// Tools are now loaded ONLY from .goneat/tools.yaml (explicit SSOT) with no
// hidden runtime merging or hardcoded defaults.

func CheckTool(t Tool) Status {
	// Validate install_commands keys to help users catch common mistakes
	// (e.g., using platform keys like "linux" instead of installer kinds like "mise")
	ValidateInstallerCommands(t)

	if t.Artifacts != nil {
		path, err := resolveToolPath(t.Name)
		if err == nil {
			version := detectVersionWithPath(t, path)
			status := Status{
				Name:         t.Name,
				Present:      true,
				Version:      version,
				Instructions: fmt.Sprintf("Managed binary: %s", path),
			}
			applyVersionPolicy(t, &status)
			if pathBinary, pathErr := exec.LookPath(t.Name); pathErr == nil && pathBinary != path {
				logger.Warn(fmt.Sprintf("%s also found in PATH at %s - managed binary at %s will be preferred", t.Name, pathBinary, path))
			}
			return status
		}
		if errors.Is(err, os.ErrNotExist) {
			return Status{
				Name:         t.Name,
				Present:      false,
				Instructions: installInstruction(t),
			}
		}
		logger.Warn(fmt.Sprintf("resolver error for %s: %v", t.Name, err))
	}

	if binaryPath, err := exec.LookPath(t.Name); err == nil {
		status := Status{
			Name:    t.Name,
			Present: true,
			Version: detectVersionWithPath(t, binaryPath),
		}
		applyVersionPolicy(t, &status)
		if hint := managedBinaryNotFirstHint(t, binaryPath, status); hint != "" {
			status.Instructions = hint
			logger.Warn(hint)
		} else if shadow := staleManagedShadowHint(t, binaryPath, status.Version); shadow != "" {
			status.Instructions = shadow
			logger.Warn(shadow)
		}
		return status
	}

	if t.Kind == "system" && strings.TrimSpace(t.DetectCommand) != "" {
		parts := strings.Fields(t.DetectCommand)
		if len(parts) > 0 {
			if output, ok := tryCommand(parts[0], parts[1:]...); ok {
				status := Status{
					Name:    t.Name,
					Present: true,
					Version: sanitizeVersion(output),
				}
				applyVersionPolicy(t, &status)
				return status
			}
		}
	}

	// Enhanced PATH detection for Go tools
	if t.Kind == "go" {
		return checkGoToolInstallation(t)
	}

	var commonPaths []string
	if goBin := getGoBinPath(); goBin != "" {
		commonPaths = append(commonPaths, goBin)
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		commonPaths = append(commonPaths, filepath.Join(homeDir, "go", "bin"))
	}

	var foundPath string
	for _, checkPath := range commonPaths {
		fullPath := filepath.Join(checkPath, t.Name)
		if _, err := os.Stat(fullPath); err == nil {
			foundPath = fullPath
			break
		}
	}

	if foundPath != "" {
		return Status{
			Name:         t.Name,
			Present:      false,
			Instructions: buildPathInstructions(foundPath),
		}
	}

	return Status{
		Name:         t.Name,
		Present:      false,
		Instructions: installInstruction(t),
	}
}

// checkGoToolInstallation provides enhanced detection for Go-installed tools
func checkGoToolInstallation(t Tool) Status {
	return checkGoToolInstallationWith(t, detectVersionWithPath)
}

type toolVersionDetector func(Tool, string) string

func checkGoToolInstallationWith(t Tool, detect toolVersionDetector) Status {
	// Check if Go is available for installation
	goAvailable := commandExists("go")
	if !goAvailable {
		return Status{
			Name:         t.Name,
			Present:      false,
			Instructions: "Go toolchain not found. Install Go first: https://go.dev/dl/",
		}
	}

	// Check expected Go bin locations for the tool
	var candidatePaths []string
	if goBin := getGoBinPath(); goBin != "" {
		candidatePaths = append(candidatePaths, filepath.Join(goBin, t.Name))
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		candidatePaths = append(candidatePaths, filepath.Join(homeDir, "go", "bin", t.Name))
	}

	// Check if tool binary exists in any expected location
	for _, candidatePath := range candidatePaths {
		if _, err := os.Stat(candidatePath); err == nil {
			// Tool is installed but not in PATH
			return Status{
				Name:         t.Name,
				Present:      false,
				Version:      detect(t, candidatePath),
				Instructions: buildEnhancedPathInstructions(candidatePath, t.Name),
			}
		}
	}

	// Tool is not installed - provide installation instructions
	return Status{
		Name:         t.Name,
		Present:      false,
		Instructions: fmt.Sprintf("Tool not installed. Run: go install %s", t.InstallPackage),
	}
}

// ValidateFoundationTools performs proactive checks for foundation tools accessibility
func ValidateFoundationTools() []string {
	var warnings []string

	// Check Go toolchain availability (critical for many tools)
	if !commandExists("go") {
		warnings = append(warnings, "Go toolchain not found in PATH. Many foundation tools require Go to be installed and accessible.")
	} else {
		// Check if Go bin directory is in PATH
		goBinPath := getGoBinPath()
		if goBinPath != "" {
			pathDirs := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))
			inPath := false
			for _, dir := range pathDirs {
				if dir == goBinPath {
					inPath = true
					break
				}
			}
			if !inPath {
				warnings = append(warnings, fmt.Sprintf("Go bin directory (%s) is not in PATH. Go-installed tools may not be accessible.", goBinPath))
			}
		}
	}

	// Check for common PATH issues that affect foundation tools
	if runtime.GOOS != "windows" {
		homeDir, err := os.UserHomeDir()
		if err == nil {
			localBin := filepath.Join(homeDir, ".local", "bin")
			if _, err := os.Stat(localBin); err == nil {
				// .local/bin exists, check if it's in PATH
				pathDirs := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))
				inPath := false
				for _, dir := range pathDirs {
					if dir == localBin {
						inPath = true
						break
					}
				}
				if !inPath {
					warnings = append(warnings, "~/.local/bin exists but is not in PATH. Some tools may install there.")
				}
			}
		}
	}

	return warnings
}

func InstallTool(t Tool) Status {
	switch t.Kind {
	case "system":
		if t.Artifacts != nil {
			return installArtifactTool(t)
		}
		return installSystemTool(t)
	case "node":
		// Node/bun/npm managed tools install via package managers similar to system tools.
		// If we add npm/bun-specific handling later, wire it here.
		return installSystemTool(t)
	case "go":
		return installGoTool(t)
	case "cargo":
		return installCargoTool(t)
	case "bundled-go":
		return Status{
			Name:         t.Name,
			Present:      false,
			Installed:    false,
			Instructions: "Install Go toolchain first: https://go.dev/dl/ (gofmt is bundled)",
		}
	default:
		return Status{
			Name:         t.Name,
			Present:      false,
			Installed:    false,
			Instructions: installInstruction(t),
		}
	}
}

func installArtifactTool(t Tool) Status {
	toolConfig := tools.Tool{
		Name:      t.Name,
		Artifacts: t.Artifacts,
	}

	opts := tools.InstallOptions{
		Version: "",
		Force:   false,
	}

	_, err := tools.InstallArtifact(toolConfig, opts)
	if err != nil {
		return Status{
			Name:      t.Name,
			Present:   false,
			Installed: false,
			Error:     fmt.Errorf("artifact installation failed: %w", err),
			Instructions: fmt.Sprintf("Failed to install %s via artifacts. Error: %v\n"+
				"Try installing manually or check network connectivity.", t.Name, err),
		}
	}

	path, resolveErr := resolveToolPath(t.Name)
	if resolveErr != nil {
		logger.Warn(fmt.Sprintf("artifact installed but resolver failed: %v", resolveErr))
	} else {
		logger.Info(fmt.Sprintf("artifact installed successfully: %s", path))
	}

	version := ""
	if resolveErr == nil {
		version = detectVersionWithPath(t, path)
	}

	status := Status{
		Name:      t.Name,
		Present:   resolveErr == nil,
		Installed: true,
		Version:   version,
	}
	if resolveErr == nil {
		status.Instructions = fmt.Sprintf("Managed binary: %s", path)
	}

	applyVersionPolicy(t, &status)
	return status
}

func installSystemTool(t Tool) Status {
	return installSystemToolWith(t, executeInstallerCommandWithOutput, isInstallerAvailable)
}

func installSystemToolWith(t Tool, run installerExec, available installerAvail) Status {
	if t.Artifacts != nil {
		return installArtifactTool(t)
	}

	platform := getCurrentPlatform()
	if IsReportOnly(t) {
		return Status{
			Name:         t.Name,
			Present:      false,
			Installed:    false,
			Instructions: reportOnlyInstructions(t, platform),
		}
	}

	attempts := buildInstallerAttemptsWith(t, platform, available)
	status := Status{Name: t.Name}
	var lastErr error

	for i := range attempts {
		attempt := &attempts[i]
		if attempt.command == "" {
			continue
		}
		if !attempt.available {
			continue
		}
		logger.Info(fmt.Sprintf("Installing %s via %s", t.Name, attempt.kind), logger.String("command", attempt.command))
		output, exitCode, err := run(attempt.command)
		if err != nil {
			logger.Warn(
				fmt.Sprintf("installer %s failed for %s", attempt.kind, t.Name),
				logger.Int("exit_code", exitCode),
				logger.String("output", truncateInstallerOutput(output)),
				logger.Err(err),
			)
			attempt.instructions = fmt.Sprintf("%s (failed: exit %d, output: %s)", attempt.instructions, exitCode, firstLine(truncateInstallerOutput(output)))
			lastErr = fmt.Errorf("installer %s failed: %w", attempt.kind, err)
			continue
		}
		if trimmed := strings.TrimSpace(output); trimmed != "" {
			logger.Debug(fmt.Sprintf("installer %s output for %s", attempt.kind, t.Name), logger.String("output", truncateInstallerOutput(trimmed)))
		}

		// after successful attempt, refresh status
		status.Installed = true
		lastErr = nil
		status.Present = false
		// go-install writes to $GOBIN. LookPath can still hit a below-minimum
		// PATH binary (for example distro yq); the install result must report
		// the managed binary. CheckTool stays PATH-first and fail-closed.
		if attempt.kind == installerGoInstall {
			if goBin := getGoBinPath(); goBin != "" {
				if managed := firstExistingToolPath(t, goBin); managed != "" {
					status.Present = true
					status.Version = sanitizeVersion(detectVersionWithPath(t, managed))
					applyVersionPolicy(t, &status)
					if pathBinary, err := exec.LookPath(t.Name); err != nil || !samePath(pathBinary, managed) {
						hint := fmt.Sprintf("Installed %s at %s. export PATH=%q:$PATH", t.Name, managed, goBin)
						status.Instructions = hint
						logger.Warn(hint)
					}
					return status
				}
			}
		}
		for _, bin := range candidateBinaryNames(t) {
			if _, err := exec.LookPath(bin); err == nil {
				status.Present = true
				status.Version = sanitizeVersion(detectVersion(t))
				applyVersionPolicy(t, &status)
				return status
			}
		}

		// Tool installed but not in PATH - check shim directories
		shimPath := GetShimPath(string(attempt.kind))
		if shimPath != "" {
			for _, bin := range candidateBinaryNames(t) {
				toolPath := filepath.Join(shimPath, bin)
				if runtime.GOOS == "windows" {
					toolPath += ".exe"
				}

				// Check if tool exists in shim directory
				if _, err := os.Stat(toolPath); err == nil {
					logger.Info(fmt.Sprintf("%s installed to %s but not in PATH", bin, shimPath))

					// Extend PATH for goneat's process so subsequent tool checks work
					if !IsPathInPATH(shimPath) {
						pathMgr := NewPathManager()
						pathMgr.AddToSessionPATH(shimPath)
						logger.Info(fmt.Sprintf("Extended goneat's PATH to include %s", shimPath))
					}

					// Check if tool is now accessible
					if _, err := exec.LookPath(bin); err == nil {
						status.Present = true
						status.Version = sanitizeVersion(detectVersion(t))
						applyVersionPolicy(t, &status)

						// Provide instructions for persistent PATH setup
						status.Instructions = BuildPATHInstructions(bin, shimPath, string(attempt.kind))
						return status
					}

					// Tool exists but still not accessible - provide instructions
					status.Instructions = BuildPATHInstructions(bin, shimPath, string(attempt.kind))
					return status
				}
			}
		}

		// Fallback: installed but not in PATH, best-effort detection in Go bin
		if goBin := getGoBinPath(); goBin != "" {
			for _, bin := range candidateBinaryNames(t) {
				checkPath := filepath.Join(goBin, bin)
				if _, err := os.Stat(checkPath); err == nil {
					status.Instructions = buildPathInstructions(checkPath)
					return status
				}
			}
		}

		// Provide generic guidance if command not discovered
		attempt.instructions = fmt.Sprintf("Installed using %s, but binary not found in PATH. Check installation output and update PATH if needed.", attempt.kind)
		break
	}

	if status.Instructions == "" {
		status.Instructions = summarizeInstallerInstructions(attempts)
	}
	if status.Instructions == "" {
		status.Instructions = installInstruction(t)
	}
	status.Present = false

	switch {
	case status.Installed:
		status.Error = fmt.Errorf("%s installed but not detected in PATH", t.Name)
	case lastErr != nil:
		if hint := brewUnavailableHint(t, attempts); hint != "" {
			status.Error = fmt.Errorf("%s (%v)", hint, lastErr)
		} else {
			status.Error = lastErr
		}
	default:
		if hint := brewUnavailableHint(t, attempts); hint != "" {
			status.Error = errors.New(hint)
		} else {
			status.Error = fmt.Errorf("no available installer succeeded for %s", t.Name)
		}
	}
	return status
}

// IsReportOnly reports whether the tool is explicitly advisory on this platform.
// A platform-specific value overrides the optional "all" default. Installation
// methods alone never make a required tool advisory.
func IsReportOnly(t Tool) bool {
	if advisory, ok := t.Advisory[getCurrentPlatform()]; ok {
		return advisory
	}
	return t.Advisory["all"]
}

// CountsTowardMissing reports whether an absent tool should fail `doctor tools`.
// Report-only tools and tools that do not apply to this platform do not.
func CountsTowardMissing(t Tool, status Status) bool {
	if !SupportsCurrentPlatform(t) {
		return false
	}
	if IsReportOnly(t) {
		return false
	}
	return !status.Present
}

// NeedsVersionRemediation reports whether a present tool should be reinstalled
// during `--install` because it is below minimum or disallowed.
func NeedsVersionRemediation(status Status) bool {
	if status.PolicyEvaluation == nil {
		return false
	}
	return status.PolicyEvaluation.IsDisallowed || !status.PolicyEvaluation.MeetsMinimum
}

func reportOnlyInstructions(t Tool, platform string) string {
	attempts := buildInstallerAttempts(t, platform)
	if hint := summarizeInstallerInstructions(attempts); hint != "" {
		return hint
	}
	if cmd := defaultInstallerCommand(t, installerManual); cmd != "" {
		return cmd
	}
	return installInstruction(t)
}

func brewUnavailableHint(t Tool, attempts []installerAttempt) string {
	var brewCmd string
	hasBrew := false
	brewAvailable := false
	brewFailed := false
	otherAvailable := false
	for _, attempt := range attempts {
		if attempt.kind == installerBrew {
			hasBrew = true
			brewAvailable = attempt.available
			brewCmd = attempt.command
			if strings.Contains(attempt.instructions, "(failed:") {
				brewFailed = true
			}
			continue
		}
		if attempt.available {
			otherAvailable = true
		}
	}
	if !hasBrew || otherAvailable {
		return ""
	}
	if brewAvailable && !brewFailed {
		return ""
	}
	if brewCmd == "" {
		brewCmd = fmt.Sprintf("brew install %s", t.Name)
	}
	reason := "Homebrew is not installed"
	if brewFailed {
		reason = "Homebrew is not functional"
	}
	return fmt.Sprintf("%s unavailable: %s. Install Homebrew (see %s) then run: %s", t.Name, reason, packageManagerDocPath, brewCmd)
}

// PendingInstallCommand returns the installer command that doctor would show
// in the interactive install prompt (`using: <command>`).
func PendingInstallCommand(t Tool) string {
	attempts := buildInstallerAttempts(t, getCurrentPlatform())
	var first string
	for _, attempt := range attempts {
		if attempt.command == "" {
			continue
		}
		if first == "" {
			first = attempt.command
		}
		if attempt.available {
			return attempt.command
		}
	}
	if first != "" {
		return first
	}
	return strings.TrimSpace(installInstruction(t))
}

func resolveToolPath(toolName string) (string, error) {
	return tools.ResolveBinary(toolName, tools.ResolveOptions{
		EnvOverride: getEnvOverrideForTool(toolName),
		AllowPath:   true,
	})
}

func getEnvOverrideForTool(toolName string) string {
	switch toolName {
	case "syft":
		return "GONEAT_TOOL_SYFT"
	case "grype":
		return "GONEAT_TOOL_GRYPE"
	default:
		return ""
	}
}

// staleManagedShadowHint reports when a stale managed copy in ~/.goneat/tools/bin
// is older than the active PATH binary (e.g., an old managed syft@1.33.0 alongside
// a newer Homebrew syft in PATH).
func staleManagedShadowHint(t Tool, pathBinary string, pathVersion string) string {
	if strings.TrimSpace(pathVersion) == "" {
		return ""
	}
	managed, err := tools.FindManagedBinaries(t.Name)
	if err != nil || len(managed) == 0 {
		return ""
	}
	var stale []string
	for _, m := range managed {
		if m.Path == pathBinary {
			continue
		}
		cmp, cmpErr := versioning.Compare(versioning.SchemeSemverFull, m.Version, pathVersion)
		if cmpErr == nil && cmp == versioning.ComparisonLess {
			stale = append(stale, fmt.Sprintf("%s@%s (%s)", t.Name, m.Version, m.Path))
		}
	}
	if len(stale) == 0 {
		return ""
	}
	return fmt.Sprintf("stale managed %s copy older than PATH %s (%s): %s; remove stale directory under ~/.goneat/tools/bin/ or upgrade",
		t.Name, pathVersion, pathBinary, strings.Join(stale, ", "))
}

func detectVersionWithPath(t Tool, binaryPath string) string {
	if binaryPath == "" {
		return ""
	}

	if t.Kind == "go" {
		return detectGoToolVersionAtPathWith(t, binaryPath, detectGoBinaryVersion)
	}

	if len(t.VersionArgs) > 0 {
		if output, ok := tryCommand(binaryPath, t.VersionArgs...); ok {
			return sanitizeVersion(output)
		}
	}
	if len(t.CheckArgs) > 0 {
		if output, ok := tryCommand(binaryPath, t.CheckArgs...); ok {
			return extractFirstVersionToken(output)
		}
	}
	if t.DetectCommand != "" {
		parts := strings.Fields(t.DetectCommand)
		if len(parts) > 0 {
			if output, ok := tryCommand(binaryPath, parts[1:]...); ok {
				return sanitizeVersion(output)
			}
		}
	}
	return ""
}

type goBinaryVersionReader func(string) string

func detectGoToolVersionAtPathWith(t Tool, binaryPath string, readBuildVersion goBinaryVersionReader) string {
	for _, args := range [][]string{t.VersionArgs, t.CheckArgs} {
		if len(args) == 0 {
			continue
		}
		if output, ok := tryCommand(binaryPath, args...); ok {
			if version := extractFirstVersionToken(output); version != "" {
				return version
			}
		}
	}

	if t.DetectCommand != "" {
		parts := strings.Fields(t.DetectCommand)
		if len(parts) > 0 {
			if output, ok := tryCommand(binaryPath, parts[1:]...); ok {
				if version := extractFirstVersionToken(output); version != "" {
					return version
				}
			}
		}
	}

	if readBuildVersion == nil {
		return ""
	}
	return readBuildVersion(binaryPath)
}

func installGoTool(t Tool) Status {
	if _, err := exec.LookPath("go"); err != nil {
		return Status{
			Name:         t.Name,
			Present:      false,
			Installed:    false,
			Error:        fmt.Errorf("'go' toolchain not found in PATH"),
			Instructions: fmt.Sprintf("Install Go toolchain (see %s)\nThen run: %s", packageManagerDocPath, goInstallCommand(t)),
		}
	}

	installCmd := exec.Command("go", "install", t.InstallPackage) // #nosec G204
	var stdout, stderr bytes.Buffer
	installCmd.Stdout = &stdout
	installCmd.Stderr = &stderr
	if err := installCmd.Run(); err != nil {
		present := commandExists(t.Name)
		return Status{
			Name:         t.Name,
			Present:      present,
			Installed:    false,
			Error:        fmt.Errorf("install failed: %v, stderr: %s", err, strings.TrimSpace(stderr.String())),
			Instructions: goInstallCommand(t),
		}
	}

	installedPath := goInstalledBinaryPath(t.Name)
	status := Status{
		Name:      t.Name,
		Installed: true,
	}
	if binaryPath, err := exec.LookPath(t.Name); err == nil {
		status.Present = true
		status.Version = detectVersionWithPath(t, binaryPath)
		applyVersionPolicy(t, &status)
		verifyGoInstallResult(t, &status, binaryPath, installedPath)
		return status
	}

	if installedPath != "" {
		if _, err := os.Stat(installedPath); err == nil {
			status.Present = false
			status.Version = detectVersionWithPath(t, installedPath)
			status.Error = fmt.Errorf("go install wrote %s, but %s is not active in PATH", installedPath, t.Name)
			status.Instructions = buildPathInstructions(installedPath)
			return status
		}
	}

	status.Present = false
	status.Error = fmt.Errorf("go install succeeded but %s not found in PATH", t.Name)
	status.Instructions = fmt.Sprintf("Tool should be available under %s. Update PATH and retry.", getGoBinPath())
	return status
}

func goInstalledBinaryPath(toolName string) string {
	goBin := getGoBinPath()
	if goBin == "" {
		return ""
	}
	name := toolName
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(goBin, name)
}

func verifyGoInstallResult(t Tool, status *Status, activePath, installedPath string) {
	if status == nil {
		return
	}
	if err := ValidateUpgradeResult(t, *status); err != nil {
		if installedPath != "" && !sameBinaryFile(activePath, installedPath) {
			if _, statErr := os.Stat(installedPath); statErr == nil {
				status.Error = fmt.Errorf(
					"go install wrote %s, but PATH still resolves %s %s at %s: %w",
					installedPath,
					t.Name,
					versionOrUnknown(status.Version),
					activePath,
					err,
				)
				status.Instructions = fmt.Sprintf(
					"Put %s before %s in PATH, then rerun 'goneat doctor tools --tools %s'.",
					filepath.Dir(installedPath),
					filepath.Dir(activePath),
					t.Name,
				)
				return
			}
		}
		status.Error = fmt.Errorf("go install completed, but the active %s binary does not satisfy the configured policy: %w", t.Name, err)
	}
}

func sameBinaryFile(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	if leftErr == nil && rightErr == nil && filepath.Clean(leftAbs) == filepath.Clean(rightAbs) {
		return true
	}

	leftInfo, leftErr := os.Stat(left)
	rightInfo, rightErr := os.Stat(right)
	return leftErr == nil && rightErr == nil && os.SameFile(leftInfo, rightInfo)
}

func versionOrUnknown(version string) string {
	if strings.TrimSpace(version) == "" {
		return "(version unknown)"
	}
	return version
}

// ValidateUpgradeResult verifies that the active binary satisfies the configured
// version policy after an installer reports success.
func ValidateUpgradeResult(t Tool, status Status) error {
	if !status.Present {
		return fmt.Errorf("%s is not active in PATH after upgrade", t.Name)
	}
	if t.VersionPolicy.IsZero() {
		return nil
	}
	if status.PolicyError != nil {
		return status.PolicyError
	}
	if status.PolicyEvaluation == nil {
		return fmt.Errorf("unable to evaluate active %s version %q", t.Name, status.Version)
	}

	eval := status.PolicyEvaluation
	if eval.IsDisallowed {
		return fmt.Errorf("active version %s is disallowed", eval.ActualVersion)
	}
	if !eval.MeetsMinimum {
		return fmt.Errorf("active version %s is below minimum %s", eval.ActualVersion, eval.MinimumVersion)
	}
	if strings.TrimSpace(eval.RecommendedVersion) != "" && !eval.MeetsRecommended {
		return fmt.Errorf("active version %s is below recommended %s", eval.ActualVersion, eval.RecommendedVersion)
	}
	return nil
}

func installCargoTool(t Tool) Status {
	if _, err := exec.LookPath("cargo"); err != nil {
		return Status{
			Name:         t.Name,
			Present:      false,
			Installed:    false,
			Error:        fmt.Errorf("'cargo' (Rust toolchain) not found in PATH"),
			Instructions: fmt.Sprintf("Install Rust toolchain: https://rustup.rs/\nThen run: %s", cargoInstallCommand(t)),
		}
	}

	installCmd := exec.Command("cargo", "install", t.InstallPackage) // #nosec G204
	var stdout, stderr bytes.Buffer
	installCmd.Stdout = &stdout
	installCmd.Stderr = &stderr
	if err := installCmd.Run(); err != nil {
		present := commandExists(t.Name)
		return Status{
			Name:         t.Name,
			Present:      present,
			Installed:    false,
			Error:        fmt.Errorf("cargo install failed: %v, stderr: %s", err, strings.TrimSpace(stderr.String())),
			Instructions: cargoInstallCommand(t),
		}
	}

	status := Status{
		Name:      t.Name,
		Installed: true,
		Version:   detectVersion(t),
	}
	if _, err := exec.LookPath(t.Name); err == nil {
		status.Present = true
		applyVersionPolicy(t, &status)
		return status
	}

	// Check cargo bin directory
	if cargoBin := getCargoBinPath(); cargoBin != "" {
		candidate := filepath.Join(cargoBin, t.Name)
		if _, err := os.Stat(candidate); err == nil {
			status.Present = false
			status.Instructions = buildPathInstructions(candidate)
			return status
		}
	}

	status.Present = false
	status.Error = fmt.Errorf("cargo install succeeded but %s not found in PATH", t.Name)
	status.Instructions = fmt.Sprintf("Tool should be available under %s. Update PATH and retry.", getCargoBinPath())
	return status
}

func detectVersion(t Tool) string {
	binaryPath := t.Name
	if resolvedPath, err := exec.LookPath(t.Name); err == nil {
		binaryPath = resolvedPath
	}
	return detectVersionWithPath(t, binaryPath)
}

func tryCommand(name string, args ...string) (string, bool) {
	cmd := exec.Command(name, args...) // #nosec G204 - probes installed tool versions; name and args are from the internal doctor tool registry (e.g. "golangci-lint --version"), not user-controlled input
	var out bytes.Buffer
	var errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		// Some tools print to stderr; still capture any useful text
		if s := strings.TrimSpace(errb.String()); s != "" {
			return s, true
		}
		return "", false
	}
	s := strings.TrimSpace(out.String())
	if s == "" {
		// Sometimes version is on stderr
		if ss := strings.TrimSpace(errb.String()); ss != "" {
			return ss, true
		}
	}
	return s, true
}

func sanitizeVersion(s string) string {
	line := strings.TrimSpace(firstLine(s))
	prefixes := []string{
		"govulncheck: ",
		"golangci-lint has version ",
		"has version ",
	}
	for _, prefix := range prefixes {
		line = strings.TrimPrefix(line, prefix)
	}
	line = strings.TrimPrefix(line, "version ")
	line = strings.TrimPrefix(line, "Version ")
	if token := extractFirstVersionToken(line); token != "" {
		return token
	}

	// Scan all lines for a version token (handles multiline tools like
	// syft, grype, shellcheck where the version is on a subsequent line)
	versionPrefixes := []string{"version: ", "Version: ", "Version:", "version "}
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		for _, vp := range versionPrefixes {
			l = strings.TrimPrefix(l, vp)
		}
		if token := extractFirstVersionToken(l); token != "" {
			return token
		}
	}

	return line
}

// toolPrefixedVersion matches tokens such as "jq-1.7.1" or "jq-1.7.1-apple":
// a lowercase tool-name prefix, a version, and an optional suffix.
var toolPrefixedVersion = regexp.MustCompile(`^[a-z][a-z0-9]*-(\d+\.\d+(?:\.\d+)?)(?:-([0-9A-Za-z.]+))?$`)

// vendorBuildSuffixes are distributor tags on a release build, not
// prerelease identifiers. Any other suffix is kept so that prereleases such
// as "1.7.0-rc" still compare below the release.
var vendorBuildSuffixes = map[string]bool{"apple": true}

func extractFirstVersionToken(s string) string {
	line := firstLine(s)
	parts := strings.Fields(line)
	for _, p := range parts {
		if m := toolPrefixedVersion.FindStringSubmatch(p); m != nil {
			if m[2] == "" || vendorBuildSuffixes[m[2]] {
				return m[1]
			}
			return m[1] + "-" + m[2]
		}
		if looksLikeVersion(p) {
			// Strip "go" prefix from Go version strings
			// e.g., "go1.25.4" -> "1.25.4"
			// Note: Keep "v" prefix as it's valid semver
			p = strings.TrimPrefix(p, "go")
			return p
		}
	}
	return ""
}

func looksLikeVersion(s string) bool {
	// Reject tokens that are clearly not versions
	if strings.Contains(s, "://") { // URLs
		return false
	}
	if strings.HasPrefix(s, "(") { // Parenthesized URLs/notes
		return false
	}
	if strings.HasPrefix(s, "<") { // Email addresses like <user@host>
		return false
	}

	// v1.2.3 or 1.2.3 or go1.25.4 or similar
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "go") // Go version: "go1.25.4"

	// Must start with a digit after prefix stripping
	if len(s) == 0 || s[0] < '0' || s[0] > '9' {
		return false
	}

	dots := strings.Count(s, ".")
	return dots >= 1 && dots <= 3
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func applyVersionPolicy(t Tool, status *Status) {
	if status == nil {
		return
	}
	if t.VersionPolicy.IsZero() {
		return
	}
	if strings.TrimSpace(status.Version) == "" {
		status.PolicyError = fmt.Errorf("unable to determine version for %s", t.Name)
		return
	}
	eval, err := versioning.Evaluate(t.VersionPolicy, status.Version)
	if err != nil {
		status.PolicyError = err
		return
	}
	status.PolicyEvaluation = &eval
}

// managedBinaryNotFirstHint reports a PATH-order warning when LookPath found a
// below-minimum binary but $GOBIN has a policy-compliant go-install binary.
// CheckTool stays fail-closed: it does not treat the managed binary as the
// active one unless it is first on the real PATH.
func managedBinaryNotFirstHint(t Tool, pathBinary string, current Status) string {
	if current.PolicyEvaluation == nil || current.PolicyEvaluation.MeetsMinimum {
		return ""
	}
	if !hasGoInstallPriority(t) {
		return ""
	}
	goBin := getGoBinPath()
	if goBin == "" {
		return ""
	}
	name := t.Name
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	managed := filepath.Join(goBin, name)
	if _, err := os.Stat(managed); err != nil {
		return ""
	}
	if samePath(pathBinary, managed) {
		return ""
	}
	managedStatus := Status{
		Name:    t.Name,
		Present: true,
		Version: detectVersionWithPath(t, managed),
	}
	applyVersionPolicy(t, &managedStatus)
	if managedStatus.PolicyEvaluation == nil || !managedStatus.PolicyEvaluation.MeetsMinimum {
		return ""
	}
	return fmt.Sprintf(
		"PATH resolves %s (%s) before policy-compliant %s (%s). export PATH=%q:$PATH",
		pathBinary, current.Version, managed, managedStatus.Version, goBin,
	)
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return absA == absB
}

func firstExistingToolPath(t Tool, dir string) string {
	if dir == "" {
		return ""
	}
	for _, bin := range candidateBinaryNames(t) {
		path := filepath.Join(dir, bin)
		if runtime.GOOS == "windows" {
			path += ".exe"
		}
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func hasGoInstallPriority(t Tool) bool {
	for _, kind := range resolveInstallerPriority(t, getCurrentPlatform()) {
		if kind == installerGoInstall {
			return true
		}
	}
	return false
}

func buildPathInstructions(binaryPath string) string {
	dir := filepath.Dir(binaryPath)
	var b strings.Builder
	fmt.Fprintf(&b, "Tool installed at %s but not in PATH.\n", binaryPath)
	if runtime.GOOS == "windows" {
		fmt.Fprintf(&b, "Add for current session:\n  set PATH=%%PATH%%;%s\n", dir)
		fmt.Fprintf(&b, "Persist (PowerShell):\n  setx PATH \"$Env:PATH;%s\"\n", dir)
		fmt.Fprintf(&b, "Inline usage: $env:PATH=\"%s;\" + $env:PATH; goneat doctor tools --scope foundation\n", dir)
	} else {
		fmt.Fprintf(&b, "Add for current shell:\n  export PATH=\"%s:$PATH\"\n", dir)
		fmt.Fprintf(&b, "Persist (bash/zsh):\n  echo 'export PATH=\"%s:$PATH\"' >> ~/.bashrc && source ~/.bashrc\n", dir)
		b.WriteString("If you use zsh, update ~/.zshrc similarly.\n")
		fmt.Fprintf(&b, "Inline usage: PATH=\"%s:$PATH\" goneat doctor tools --scope foundation\n", dir)
	}
	b.WriteString("Run 'goneat doctor env' for PATH diagnostics.")
	return strings.TrimSpace(b.String())
}

// buildEnhancedPathInstructions provides clearer guidance for Go tools found but not in PATH
func buildEnhancedPathInstructions(binaryPath, toolName string) string {
	dir := filepath.Dir(binaryPath)
	var b strings.Builder
	fmt.Fprintf(&b, "✅ %s is installed at %s but not in PATH.\n", toolName, binaryPath)
	b.WriteString("This is common for Go tools installed with 'go install'.\n\n")

	if runtime.GOOS == "windows" {
		b.WriteString("Quick fix for current session:\n")
		fmt.Fprintf(&b, "  set PATH=%%PATH%%;%s\n\n", dir)
		b.WriteString("Make it permanent (PowerShell as Administrator):\n")
		fmt.Fprintf(&b, "  setx PATH \"$Env:PATH;%s\"\n\n", dir)
		b.WriteString("Test it works:\n")
		fmt.Fprintf(&b, "  %s --version\n", toolName)
	} else {
		b.WriteString("Quick fix for current shell:\n")
		fmt.Fprintf(&b, "  export PATH=\"%s:$PATH\"\n\n", dir)
		b.WriteString("Make it permanent (add to ~/.bashrc or ~/.zshrc):\n")
		fmt.Fprintf(&b, "  echo 'export PATH=\"%s:$PATH\"' >> ~/.bashrc && source ~/.bashrc\n\n", dir)
		b.WriteString("Test it works:\n")
		fmt.Fprintf(&b, "  %s --version\n", toolName)
	}

	b.WriteString("\nFor detailed PATH diagnostics, run: goneat doctor env")
	return strings.TrimSpace(b.String())
}

// hasSystemInstaller returns true if the tool's installer_priority includes a
// system-level package manager (brew, scoop, winget) for the current platform.
// This is used to route go/cargo tools through upgradeSystemTool when they were
// installed via a system package manager rather than go install / cargo install.
func hasSystemInstaller(t Tool) bool {
	platform := getCurrentPlatform()
	priorities := resolveInstallerPriority(t, platform)
	for _, kind := range priorities {
		switch kind {
		case installerBrew, installerScoop, installerWinget:
			return true
		}
	}
	return false
}

func resolveInstallerPriority(t Tool, platform string) []installerKind {
	if t.InstallerPriority != nil {
		if raw, ok := t.InstallerPriority[platform]; ok {
			return normalizeInstallerKeys(raw)
		}
		if raw, ok := t.InstallerPriority["all"]; ok {
			return normalizeInstallerKeys(raw)
		}
	}
	return defaultInstallerPriorityForTool(t, platform)
}

func defaultInstallerPriorityForTool(t Tool, platform string) []installerKind {
	switch t.Kind {
	case "go":
		return append([]installerKind{installerGoInstall}, defaultInstallerPriority[platform]...)
	case "cargo":
		return append([]installerKind{installerCargoInstall}, defaultInstallerPriority[platform]...)
	default:
		if p, ok := defaultInstallerPriority[platform]; ok {
			return p
		}
		return []installerKind{installerManual}
	}
}

func normalizeInstallerKeys(raw []string) []installerKind {
	priorities := make([]installerKind, 0, len(raw))
	for _, key := range raw {
		trimmed := strings.TrimSpace(strings.ToLower(key))
		if trimmed == "" {
			continue
		}
		if kind, ok := installerKindLookup[trimmed]; ok {
			priorities = append(priorities, kind)
		}
	}
	if len(priorities) == 0 {
		return []installerKind{installerManual}
	}
	return priorities
}

// ValidateInstallerCommands checks install_commands keys and warns about unrecognized installer kinds.
// This helps users catch common mistakes like using platform keys (linux, darwin) instead of installer
// kinds (mise, brew, apt-get, manual).
//
// CRITICAL: install_commands must use installer-kind keys (mise, brew, manual, etc.), NOT platform
// keys (linux, darwin, windows). Platform keys are silently ignored by the installation logic.
func ValidateInstallerCommands(t Tool) {
	if len(t.InstallCommands) == 0 {
		return
	}

	knownPlatforms := map[string]bool{
		"linux":   true,
		"darwin":  true,
		"windows": true,
		"all":     true,
	}

	for key := range t.InstallCommands {
		normalized := strings.ToLower(strings.TrimSpace(key))

		// Check if it's a known installer kind
		if _, isKnown := installerKindLookup[normalized]; isKnown {
			continue
		}

		// Warn if it looks like a platform key (common mistake)
		if knownPlatforms[normalized] {
			logger.Warn(fmt.Sprintf(
				"Tool %s: install_commands key '%s' looks like a platform. "+
					"Use installer-kind keys instead (mise, brew, apt-get, manual, etc.). "+
					"Platform keys are ignored by the installer.",
				t.Name, key))
			continue
		}

		// Warn about completely unrecognized keys
		logger.Warn(fmt.Sprintf(
			"Tool %s: install_commands key '%s' is not a recognized installer kind. "+
				"Known kinds: bun, mise, brew, apt-get, scoop, winget, pacman, dnf, yum, manual, go-install, cargo-install",
			t.Name, key))
	}
}

func isInstallerAvailable(kind installerKind) bool {
	switch kind {
	case installerBun:
		return commandExists("bun")
	case installerMise:
		return commandExists("mise")
	case installerBrew:
		path, err := exec.LookPath("brew")
		if err != nil {
			return false
		}
		return tools.BrewIsFunctional(path)
	case installerScoop:
		return commandExists("scoop")
	case installerWinget:
		return commandExists("winget")
	case installerPacman:
		return commandExists("pacman")
	case installerAptGet:
		return commandExists("apt-get")
	case installerDnf:
		return commandExists("dnf")
	case installerYum:
		return commandExists("yum")
	case installerGoInstall:
		return commandExists("go")
	case installerCargoInstall:
		return commandExists("cargo")
	case installerManual:
		// Manual installer is always "available" - it's just a script/command to execute
		// Used for bootstrapping package managers (mise, scoop) via official install scripts
		return true
	default:
		return false
	}
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func defaultInstallerCommand(t Tool, kind installerKind) string {
	switch kind {
	case installerBun:
		if cmd, ok := t.InstallCommands["bun"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("bun add -g %s", t.Name)
	case installerMise:
		alias := t.Name
		if cmd, ok := t.InstallCommands["mise"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("mise use %s@latest", alias)
	case installerBrew:
		if cmd, ok := t.InstallCommands["brew"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("brew install %s", t.Name)
	case installerScoop:
		if cmd, ok := t.InstallCommands["scoop"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("scoop install %s", t.Name)
	case installerWinget:
		if cmd, ok := t.InstallCommands["winget"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("winget install %s", t.Name)
	case installerPacman:
		if cmd, ok := t.InstallCommands["pacman"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("sudo pacman -S --noconfirm %s", t.Name)
	case installerAptGet:
		if cmd, ok := t.InstallCommands["apt-get"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("sudo apt-get install -y %s", t.Name)
	case installerDnf:
		if cmd, ok := t.InstallCommands["dnf"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("sudo dnf install -y %s", t.Name)
	case installerYum:
		if cmd, ok := t.InstallCommands["yum"]; ok && cmd != "" {
			return cmd
		}
		return fmt.Sprintf("sudo yum install -y %s", t.Name)
	case installerGoInstall:
		if t.InstallPackage != "" {
			return fmt.Sprintf("go install %s", t.InstallPackage)
		}
		return ""
	case installerCargoInstall:
		if t.InstallPackage != "" {
			return fmt.Sprintf("cargo install %s", t.InstallPackage)
		}
		return ""
	case installerManual:
		if cmd, ok := t.InstallCommands["manual"]; ok && cmd != "" {
			return cmd
		}
		return ""
	default:
		return ""
	}
}

func buildInstallerAttempts(t Tool, platform string) []installerAttempt {
	return buildInstallerAttemptsWith(t, platform, isInstallerAvailable)
}

func buildInstallerAttemptsWith(t Tool, platform string, availableFn installerAvail) []installerAttempt {
	priorities := resolveInstallerPriority(t, platform)
	attempts := make([]installerAttempt, 0, len(priorities))
	if availableFn == nil {
		availableFn = isInstallerAvailable
	}
	for _, kind := range priorities {
		command := defaultInstallerCommand(t, kind)
		instructions := command
		available := availableFn(kind)
		if !available {
			switch kind {
			case installerMise:
				instructions = fmt.Sprintf("Install mise (see %s) then run: %s", packageManagerDocPath, command)
			case installerBrew:
				instructions = fmt.Sprintf("Install Homebrew (see %s) then run: %s", packageManagerDocPath, command)
			case installerScoop:
				instructions = fmt.Sprintf("Install Scoop (see %s) then run: %s", packageManagerDocPath, command)
			case installerWinget:
				instructions = fmt.Sprintf("Ensure winget/App Installer is available (see %s) then run: %s", packageManagerDocPath, command)
			default:
				instructions = fmt.Sprintf("Ensure %s is available, then run: %s", string(kind), command)
			}
		}
		attempts = append(attempts, installerAttempt{
			kind:         kind,
			command:      command,
			available:    available && command != "",
			instructions: instructions,
		})
	}
	return attempts
}

func summarizeInstallerInstructions(attempts []installerAttempt) string {
	if len(attempts) == 0 {
		return ""
	}
	var b strings.Builder
	hasFailures := false
	for _, attempt := range attempts {
		if attempt.instructions == "" {
			continue
		}
		fmt.Fprintf(&b, "- %s\n", attempt.instructions)
		if strings.Contains(attempt.instructions, "(failed:") {
			hasFailures = true
		}
	}

	// If all attempts failed, add reference to package manager documentation
	if hasFailures && b.Len() > 0 {
		fmt.Fprintf(&b, "\nFor package manager installation guides, see: %s", packageManagerDocPath)
	}

	return strings.TrimSpace(b.String())
}

func installInstruction(t Tool) string {
	switch t.Kind {
	case "go":
		return goInstallCommand(t)
	case "cargo":
		return cargoInstallCommand(t)
	case "bundled-go":
		return "Install Go toolchain first: https://go.dev/dl/ (gofmt is included)"
	case "system", "node", "python":
		platform := getCurrentPlatform()
		if instructions := summarizeInstallerInstructions(buildInstallerAttempts(t, platform)); instructions != "" {
			return instructions
		}
		return fmt.Sprintf("Manual install required for %s. Refer to vendor documentation.", t.Name)
	default:
		return fmt.Sprintf("Manual install required for %s. Refer to vendor documentation.", t.Name)
	}
}

func goInstallCommand(t Tool) string {
	return fmt.Sprintf("go install %s", t.InstallPackage)
}

func cargoInstallCommand(t Tool) string {
	return fmt.Sprintf("cargo install %s", t.InstallPackage)
}

// getCargoBinPath returns the Cargo bin directory where tools are installed
func getCargoBinPath() string {
	// Check CARGO_HOME environment variable
	if cargoHome := os.Getenv("CARGO_HOME"); cargoHome != "" {
		return filepath.Join(cargoHome, "bin")
	}

	// Default to ~/.cargo/bin (standard Rust location)
	if homeDir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(homeDir, ".cargo", "bin")
	}

	return ""
}

// getCurrentPlatform returns the current platform identifier
func getCurrentPlatform() string {
	return runtime.GOOS
}

// SupportsCurrentPlatform checks if a tool is applicable to the current platform.
//
// CRITICAL: This function prevents platform-specific tools (e.g., Windows-only tools like "scoop")
// from being checked, reported as missing, or counted toward failures on incompatible platforms
// (e.g., macOS, Linux). Without this filtering, multi-platform CI/CD pipelines and template
// repositories will fail with "tool missing" errors for tools that are intentionally excluded
// from the current platform.
//
// Platform matching rules:
// - Empty platforms list = tool supports all platforms (no restriction)
// - "*" or "all" in platforms list = tool supports all platforms
// - Otherwise, current platform must be explicitly listed in tool.Platforms
//
// Examples:
// - platforms: ["windows"] on macOS → returns false (skip this tool)
// - platforms: ["darwin", "linux"] on macOS → returns true (check this tool)
// - platforms: [] on any platform → returns true (no restriction)
// - platforms: ["*"] on any platform → returns true (explicit "all platforms")
func SupportsCurrentPlatform(tool Tool) bool {
	currentPlatform := getCurrentPlatform()

	// No platform restriction = supports all platforms
	if len(tool.Platforms) == 0 {
		return true
	}

	// Check if current platform is explicitly listed or if wildcard is present
	for _, platform := range tool.Platforms {
		normalized := strings.TrimSpace(strings.ToLower(platform))
		if normalized == currentPlatform || normalized == "*" || normalized == "all" {
			return true
		}
	}

	// Current platform not in supported list - skip this tool
	return false
}

// TryCommand is a public wrapper for tryCommand
func TryCommand(name string, args ...string) (string, bool) {
	return tryCommand(name, args...)
}

// ExecuteInstallCommand executes an install command
func ExecuteInstallCommand(command string) error {
	// Split command into parts
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return fmt.Errorf("empty command")
	}

	// Execute the command
	// #nosec G204 - Command parts come from internal configuration, not user input
	cmd := exec.Command(parts[0], parts[1:]...)
	return cmd.Run()
}

// executeInstallerCommandWithOutput runs the installer command and captures combined output + exit code for diagnostics.
func executeInstallerCommandWithOutput(command string) (string, int, error) {
	if command == "" {
		return "", 0, nil
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", command) // #nosec G204
	} else {
		cmd = exec.Command("bash", "-lc", command) // #nosec G204
	}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	err := cmd.Run()

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok { //nolint:errorlint // stdlib type assertion is fine here
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}

	return buf.String(), exitCode, err
}

// truncateInstallerOutput bounds installer output for logging while preserving helpful diagnostics.
func truncateInstallerOutput(s string) string {
	const maxLen = 800
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "...(truncated)"
}

// candidateBinaryNames returns possible binary names for a tool derived from config.
// Uses the tool name and the first token of detect_command (if present) to avoid hardcoding per-tool aliases.
func candidateBinaryNames(t Tool) []string {
	seen := make(map[string]struct{})
	var names []string

	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		names = append(names, s)
	}

	add(strings.TrimSpace(t.Name))

	if t.DetectCommand != "" {
		parts := strings.Fields(t.DetectCommand)
		if len(parts) > 0 {
			add(parts[0])
		}
	}

	return names
}

// getGoBinPath returns the Go bin directory where tools are installed
func getGoBinPath() string {
	// First check GOBIN environment variable
	if goBin := os.Getenv("GOBIN"); goBin != "" {
		return goBin
	}

	// Then check GOPATH/bin
	if goPath := os.Getenv("GOPATH"); goPath != "" {
		return filepath.Join(goPath, "bin")
	}

	// Default to ~/go/bin (Go 1.8+ default)
	if homeDir, err := os.UserHomeDir(); err == nil {
		return filepath.Join(homeDir, "go", "bin")
	}

	return ""
}

// GetAllPackageManagerStatuses returns status for all package managers on the current platform.
func GetAllPackageManagerStatuses() []*tools.PackageManagerStatus {
	return tools.GetAllPackageManagerStatuses()
}

// UpgradeTool upgrades an installed tool to its latest version.
// It dispatches to the appropriate upgrade method based on tool kind.
func UpgradeTool(t Tool) Status {
	switch t.Kind {
	case "system", "node", "python":
		return upgradeSystemTool(t)
	case "go":
		// If the tool has a system-level installer (e.g. brew) listed in its
		// priority, prefer the system upgrade path. This handles the common
		// scenario where brew-installed binaries shadow ~/go/bin in PATH.
		if hasSystemInstaller(t) {
			return upgradeSystemTool(t)
		}
		return installGoTool(t) // go install @latest is idempotent
	case "cargo":
		return installCargoTool(t) // cargo install overwrites
	case "bundled-go":
		return Status{
			Name:  t.Name,
			Error: fmt.Errorf("cannot upgrade bundled-go tool %s independently (bundled with Go toolchain)", t.Name),
		}
	default:
		return Status{
			Name:  t.Name,
			Error: fmt.Errorf("upgrade not supported for kind %q", t.Kind),
		}
	}
}

func upgradeSystemTool(t Tool) Status {
	platform := getCurrentPlatform()
	attempts := buildUpgradeAttempts(t, platform)
	status := Status{Name: t.Name}
	var lastErr error

	for i := range attempts {
		attempt := &attempts[i]
		if attempt.command == "" {
			continue
		}
		if !attempt.available {
			continue
		}
		logger.Info(fmt.Sprintf("Upgrading %s via %s", t.Name, attempt.kind), logger.String("command", attempt.command))
		output, exitCode, err := executeInstallerCommandWithOutput(attempt.command)
		if err != nil {
			logger.Warn(
				fmt.Sprintf("upgrade %s failed for %s", attempt.kind, t.Name),
				logger.Int("exit_code", exitCode),
				logger.String("output", truncateInstallerOutput(output)),
				logger.Err(err),
			)
			lastErr = fmt.Errorf("upgrade %s failed: %w", attempt.kind, err)
			continue
		}
		if trimmed := strings.TrimSpace(output); trimmed != "" {
			logger.Debug(fmt.Sprintf("upgrade %s output for %s", attempt.kind, t.Name), logger.String("output", truncateInstallerOutput(trimmed)))
		}

		// After successful attempt, re-detect version
		status.Installed = true
		status.Present = true
		status.Version = sanitizeVersion(detectVersion(t))
		applyVersionPolicy(t, &status)
		return status
	}

	// All attempts failed
	if lastErr != nil {
		status.Error = lastErr
	} else {
		status.Error = fmt.Errorf("no available upgrade method for %s", t.Name)
	}
	return status
}

// defaultUpgradeCommand returns the upgrade command for a given installer kind.
// For brew, it uses "brew upgrade" instead of "brew install".
// For go-install and cargo-install, install commands are already idempotent upgrades.
func defaultUpgradeCommand(t Tool, kind installerKind) string {
	switch kind {
	case installerBrew:
		pkg := extractBrewPackageName(t)
		return fmt.Sprintf("brew update && brew upgrade %s", pkg)
	case installerGoInstall:
		return defaultInstallerCommand(t, kind)
	case installerCargoInstall:
		return defaultInstallerCommand(t, kind)
	case installerScoop:
		if cmd, ok := t.InstallCommands["scoop"]; ok && cmd != "" {
			pkg := extractLastToken(cmd)
			return fmt.Sprintf("scoop update %s", pkg)
		}
		return fmt.Sprintf("scoop update %s", t.Name)
	default:
		return defaultInstallerCommand(t, kind)
	}
}

// extractBrewPackageName extracts the brew package name from install commands or falls back to tool name.
func extractBrewPackageName(t Tool) string {
	if cmd, ok := t.InstallCommands["brew"]; ok && cmd != "" {
		return extractLastToken(cmd)
	}
	return t.Name
}

// extractLastToken returns the last whitespace-delimited token from a string.
// NOTE: This is intentionally simple and assumes install commands end with the
// package name (e.g. "brew install --formula yamlfmt"). If install commands ever
// include trailing flags or compound shell syntax, this extraction will need
// hardening — see extractBrewPackageName for the call site.
func extractLastToken(s string) string {
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

// buildUpgradeAttempts builds prioritized upgrade attempts, parallel to buildInstallerAttempts
// but using defaultUpgradeCommand instead of defaultInstallerCommand.
func buildUpgradeAttempts(t Tool, platform string) []installerAttempt {
	priorities := resolveInstallerPriority(t, platform)
	attempts := make([]installerAttempt, 0, len(priorities))
	for _, kind := range priorities {
		command := defaultUpgradeCommand(t, kind)
		instructions := command
		available := isInstallerAvailable(kind)
		if !available {
			instructions = fmt.Sprintf("Ensure %s is available, then run: %s", string(kind), command)
		}
		attempts = append(attempts, installerAttempt{
			kind:         kind,
			command:      command,
			available:    available && command != "",
			instructions: instructions,
		})
	}
	return attempts
}
