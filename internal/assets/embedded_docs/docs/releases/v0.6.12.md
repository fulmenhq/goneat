# Goneat v0.6.12 — Go 1.26.12 Security Patch, Managed Tool Resolution & Version Bounds

**Release Date**: 2026-12-11
**Status**: Stable

## What Changed

### Security & Dependencies

- **Go 1.26.12** is the module minimum, repository toolchain minimum, CI pin, and release build reference (fixes GO-2026-7039, GO-2026-7049, GO-2026-7051, and GO-2026-7052). Foundation tool defaults recommend 1.26.12 while retaining the generic Go 1.21.0 minimum.
- **golang.org/x/net v0.64.0** and **golang.org/x/crypto v0.60.0** resolve GO-2026-7051, GO-2026-7052, and GO-2026-5932. Bounded cooling exceptions in `.goneat/dependencies.yaml` cover the security-patch cooling window.
- **Syft 1.57.2 and Grype 0.122.1** are the minimum and recommended SBOM tool versions in both repository configuration and embedded foundation defaults.

### Managed Tool Resolution & Policy Bounds

- **Semver-aware managed binary resolution (`pkg/tools.ResolveBinary`)**: among managed binaries in `~/.goneat/tools/bin/<tool>@<version>/`, goneat now selects the highest semver candidate instead of the first directory entry, skips managed binaries below `minimum_version` with a warning, falls through to `PATH` (also version-checked), and fails closed with an actionable message naming the minimum version when no qualifying binary is found.
- **SBOM & vulnerability floor enforcement**: `NewSyftInvoker` and `NewGrypeInvoker` enforce `minimum_version` from `.goneat/tools.yaml` (falling back to embedded foundation defaults).
- **Stale managed shadow reporting**: `goneat doctor tools` warns when a stale managed copy under `~/.goneat/tools/bin/` is older than the active `PATH` binary.
- **Tool ceiling (`maximum_version`)**: added optional `maximum_version` to the tools config schema, `pkg/versioning`, `doctor tools`, and `assess` tools checks. `shfmt` carries `maximum_version: "3.15.0"` alongside `recommended_version: "3.15.0"`, and shell format assessment logs a warning when the installed `shfmt` version drifts from policy.

### Fixes & CI

- **`make verify-embeds` on fresh checkouts**: `cmd/content.go` `verifyTarget` now compares file bytes only instead of failing when Git checks out mirrored files as `0644` rather than `0640`.
- **GitHub Actions**: workflow actions are SHA-pinned to Node 24 majors (`actions/checkout`, `actions/setup-go`, `actions/setup-python`, `actions/upload-artifact`, `actions/download-artifact`, and `softprops/action-gh-release`).

## Upgrading

Building from source or with `go install` requires **Go 1.26.12 or later**. Use `GOTOOLCHAIN=go1.26.12` for release builds and pre-push checks.

If you have an older managed `syft` or `grype` directory under `~/.goneat/tools/bin/`, remove it or run `goneat doctor tools --scope sbom --install` so the minimum versions (`syft 1.57.2`, `grype 0.122.1`) are satisfied.

v0.6.12 release archives are Darwin ARM64, Linux amd64, Linux ARM64, Windows amd64, and Windows ARM64. Verify downloads as described in [Verifying a release](https://github.com/fulmenhq/goneat/blob/v0.6.12/docs/security/README.md#verifying-a-release), with `GONEAT_RELEASE_TAG=v0.6.12`.
