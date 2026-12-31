# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

> **Note**: This changelog keeps the latest 10 releases for readability. For older releases, see `docs/releases/` archive.

## [Unreleased]

## [v0.6.13] - 2026-12-31

### Added

- **Reusable offline schema validator API (`pkg/schema`)**: added `Resource`, `CompileOptions`, and `NewValidatorFromBytesWithOptions` so Go callers can compile a root schema (JSON or YAML) with an explicit `BaseURL` and fixed in-memory JSON resources once and reuse the compiled validator offline without temporary directories or per-record resource hashing.
- **Typed missing-document reporting**: added `(*AdmissionError).MissingResourceURL()` to report the exact resolved absolute document URI (without fragment) when the closed loader encounters an absent referenced document, returning empty for local pointer/anchor misses and all other admission failures. Formatted admission errors redact userinfo, query, and fragment components while preserving exact `MissingResourceURL()` values and `errors.As` traversal.

### Changed

- **Dependencies**: updated direct Go dependencies (`3leaps/canonprims` v0.2.1, `3leaps/sysprims` v0.7.3, `go-git/v5` v5.19.5, `open-policy-agent/opa` v1.23.3, `spf13/pflag` v1.1.0, `golang.org/x/{mod,net,sys,text}`, and transitive `golang.org/x/crypto` v0.61.0); removed expired temporary cooling exceptions for `golang.org/x/net` and `golang.org/x/crypto` from `.goneat/dependencies.yaml`.
- **Crucible SSOT**: bumped `fulmenhq/crucible` pin from `v0.5.0` to `v0.5.1` (adding the Tabular Exchange Standard v0.1.0 schemas, vectors, and fixtures) and synced embedded assets.
- **SBOM tools**: raised minimum and recommended versions to Syft `1.58.0` and Grype `0.124.0` in repository configuration and embedded foundation defaults.
- **Docs**: updated `goneat canon` command documentation defaults attribution to `canonprims v0.2.1` (limits unchanged).

## [v0.6.12] - 2026-12-11

### Security

- **Go**: raised the module line, repository minimum, CI pin, and release build reference to Go 1.26.12 (GO-2026-7039, GO-2026-7049, GO-2026-7051, GO-2026-7052). Foundation defaults recommend 1.26.12 and retain their generic Go 1.21.0 minimum.
- **Dependencies**: upgraded `golang.org/x/net` to v0.64.0 and `golang.org/x/crypto` to v0.60.0 (GO-2026-7051, GO-2026-7052, GO-2026-5932), with bounded cooling exceptions in `.goneat/dependencies.yaml`.

### Added

- **Managed tool resolution**: `pkg/tools.ResolveBinary` now selects the highest semver binary under `~/.goneat/tools/bin/<tool>@<version>/`, skips candidates below `minimum_version` with a warning, checks `PATH` against `minimum_version`, and fails closed when no qualifying binary is available. `NewSyftInvoker` and `NewGrypeInvoker` enforce `minimum_version` from `.goneat/tools.yaml` or embedded defaults.
- **Doctor shadow reporting**: `goneat doctor tools` warns when a stale managed copy is older than the active `PATH` binary.
- **Version ceiling (`maximum_version`)**: added optional `maximum_version` support across the tools schemas, `pkg/versioning`, `doctor tools`, and `assess` tools checks. `shfmt` sets `maximum_version: "3.15.0"`, and shell format assessment logs version drift.

### Changed

- **SBOM tools**: raised minimum and recommended versions to Syft 1.57.2 and Grype 0.122.1 in both repository configuration and embedded defaults. Removed the expired `shfmt` cooling exception from `.goneat/tools.yaml`.
- **CI**: SHA-pinned GitHub Actions workflows to Node 24 majors (`actions/checkout`, `actions/setup-go`, `actions/setup-python`, `actions/upload-artifact`, `actions/download-artifact`, `softprops/action-gh-release`).

### Fixed

- **Embedded asset verification**: `verifyTarget` in `cmd/content.go` compares bytes only so `make verify-embeds` succeeds in fresh checkouts with `0644` file modes.

## [v0.6.11] - 2026-12-04

### Fixed

- **Hooks**: `format` and `dependencies` commands in `.goneat/hooks.yaml` ran hook mode again instead of the command, without end. They now run once as a child goneat process; the manifest timeout or an interrupt stops the child and its process tree (via `github.com/3leaps/sysprims`). Hook mode refuses to run inside a hook command (`GONEAT_HOOK_CHILD`).
- **Assess**: the `format` category now checks Markdown and JSON files with the same formatter checks as `goneat format --check`, as it already did for YAML, and reports drift as `markdown-format` / `json-format` at medium severity. Invalid JSON is reported as `json-syntax`. With `--fix` (`--mode fix`), assess also rewrites Markdown and JSON files as `goneat format` does.

### Changed

- **shfmt**: the recommended version is 3.15.0 (was 3.13.1), and tool installs pin `mvdan.cc/sh/v3/cmd/shfmt@v3.15.0` instead of `@latest`. shfmt 3.15.0 indents continuation lines differently from 3.13.1; developer hosts and CI runners should use the same version. A tool-specific cooling exception in goneat's own `.goneat/tools.yaml` covers v3.15.0 until 2026-12-08. goneat's own assess config runs shfmt check-only (`fix: false`). Three release scripts use `if ! cmd; then ... fi` so they format the same under 3.13.1 and 3.15.0.
- **Release key pin**: `docs/security/release-signing-keys.asc` holds the primary and the signing subkey only; the encryption subkey is removed. Primary and signing subkey are unchanged, so the fingerprint anchors are unchanged. Pin verification requires exactly one signing subkey and no other subkey, except at tags v0.6.4 through v0.6.10, whose exports also carry the encryption subkey.

## [v0.6.10] - 2026-12-03

### Changed

- **canonprims**: updated to v0.1.5. The upstream standalone binary is now named `canonprims`; goneat's `canon` subcommand is unchanged.
- **CI**: runner images use digest-pinned fulmen-toolbox v0.5.16 references.
- **Release tooling**: release public identity follows 3leaps/crucible PDR-0008. The minisign pin is `docs/security/goneat-minisign.pub` (published asset name unchanged), with `keys/expected-fingerprints.ndjson` and `config/release/tagger-identity.txt` beside the existing pins. decernor 0.1.8 or newer, bound through `GONEAT_DECERNOR_BIN`, derives and verifies the anchors; staging publishes the pins committed at the tag. Every tag-consuming target takes `GONEAT_RELEASE_TAG` and a bare `RELEASE_TAG` is refused. The tag workflow verifies each tag against its committed pin in a read-only job. `GONEAT_MINISIGN_PUB`, `GONEAT_RELEASE_TRUST`, `GONEAT_RELEASE_PIN_REF`, unprefixed signing variables and `make release-export-minisign-key` are removed.

### Security

- **Dependencies**: `go.opentelemetry.io/otel`, `otel/sdk`, `otel/trace` and `otel/metric` requirement floors at v1.47.0 remove GO-2026-6975 and GHSA-q7gw-24fr-5p69 from the selected module graph. Neither is reachable from goneat code.

## [v0.6.9] - 2026-11-20

### Changed

- **Go**: the module line, repository minimum, CI and release reference are Go 1.26.11. Foundation defaults recommend 1.26.11 and retain their generic Go 1.21.0 minimum.
- **SBOM tools**: minimum and recommended versions are Syft 1.57.1 and Grype 0.121.3.
- **gosec**: the recommended version and cloud bootstrap pin are 2.30.0. The interim unreleased Go 1.27 workaround is retired; release builds remain on Go 1.26.11.
- **CI**: runner images use digest-pinned fulmen-toolbox v0.5.15 references.
- **Crucible**: vendored SSOT assets and their embedded copies are synced from Crucible v0.5.0, replacing v0.4.5.

### Fixed

- **Crucible schema**: the vendored ADR lifecycle status schema is a valid Draft 2020-12 schema. Its status descriptions and sort order moved from `/definitions` to `/x-adr-metadata`.

### Security

- **Dependencies**: an explicit `github.com/klauspost/compress v1.20.2` requirement floor removes GO-2026-6865 from the selected module graph. The existing GO-2026-5932 not-imported exception is unchanged.

## [v0.6.8] - 2026-11-10

### Added

- **Canonical JSON**: `goneat canon jcs` writes RFC 8785 (JCS) canonical bytes from a file or standard input, using the pure-Go `github.com/3leaps/canonprims` library. `--check`, `--digest` (`sha256:<hex>`) and `--vector` select other outputs; `--ndjson-array` (with `--head N`) and `--sort-set` build canonical arrays and sets. Input limits are configurable and refusals carry stable identifiers. `goneat canon info` describes the scheme and its conformance corpus. See [canon](docs/user-guide/commands/canon.md).

### Changed

- **Schema validation**: schemas used to validate data (`schema validate-data`, `validate suite`, the config-to-schema checks of the `schema` assessment, and goneat's own config, hooks manifest and source SBOM checks) are compiled by one engine, [santhosh-tekuri/jsonschema](https://github.com/santhosh-tekuri/jsonschema) v6, replacing `gojsonschema`. `$schema` is always honoured for Draft-04, -06, -07, 2019-09 and 2020-12; schemas without `$schema` validate as Draft-07. `format` is asserted in every dialect, and unknown format names are schema errors. `$ref` resolves only within the schema, to `--ref-dir` schemas by `$id`, and to the built-in metaschemas; nothing is fetched. JSON data is read exactly. `schema validate-schema` checks schemas against the engine's built-in metaschemas. `validate-data` JSON output and `pkg/schema` results report the engine, dialect, dialect source, format mode and leap policy. Error messages use the engine's wording. See [Validation behaviour](docs/user-guide/commands/schema.md#validation-behaviour).
- **Schema validation**: `date`, `time`, `date-time`, `email` and `idn-email` use goneat's own syntax checkers. `time` accepts second 60 only at UTC-equivalent 23:59:60; `date-time` also requires the last day of the UTC month. `idn-email` checks internationalized domain labels with UTS 46 registration validation plus goneat's hyphen and CONTEXTO rules. Extents are in [Owned format checkers](docs/user-guide/commands/schema.md#owned-format-checkers).
- **Tools**: `advisory` in tool configuration is a per-platform map (`all`, `darwin`, `linux`, `windows`; a platform value, including `false`, overrides `all`). A missing advisory tool does not fail `doctor tools` or the tools assessment, and doctor prints install instructions instead of installing. Installed advisory tools still get version-policy checks. Linux minisign is advisory.

### Fixed

- **Dependencies (cooling)**: a malformed exception `until` fails closed. `until` is read as literal text, including through YAML merge keys, and is exclusive at 00:00 UTC. A present but null, empty, malformed, wrong-typed or time-of-day `until` is a config error: the exception is dropped, an `exception_config_invalid` violation (high) is added, and it fails the gate even under `alert_only` or the grace period. Only an absent `until` means no expiry. Go dependency analysis reports cooling config errors as high `configuration` issues.
- **Security (govulncheck)**: findings are downgraded only by explicit advisory IDs in `.goneat/dependencies.yaml`; goneat no longer builds in classification for a specific advisory. An allowlisted finding is reported as info only after a complete, successful run with consistent report evidence. Unlisted, expired, malformed or duplicate entries leave the finding high. The observation grade is kept in the report. When an allowlisted finding's advisory names a tagged fix release, goneat adds an info hint to upgrade. The check stays offline.

### Notes

- Cooling exceptions with a malformed `until` that used to apply indefinitely no longer apply.
- Repositories that relied on the built-in GO-2026-5932 classification must add an entry for it to `.goneat/dependencies.yaml`.
- Schemas that were accepted before can now be refused: unknown `format` names, references outside the schema and `--ref-dir`, the unversioned `$schema` alias, and invalid schemas are reported as schema errors.
- Data that previously passed can now fail: malformed dates and times, out-of-range offsets, misplaced leap seconds, invalid mailboxes, keywords next to `$ref` in 2020-12 schemas, inexact JSON numbers, and JSON with invalid UTF-8 or unpaired surrogate escapes.
- Data that was previously refused can now pass: valid leap-second spellings, lowercase `t` and `z` in dates and times, valid mailboxes that were rejected before, and non-string values under a format-only schema. These remain syntax checks.
- The hooks manifest schema now declares Draft-07 and carries its URL as `$id`.
- `GONEAT_OFFLINE_SCHEMA_VALIDATION` no longer has any effect.

## [v0.6.7] - 2026-10-29

### Fixed

- **Doctor**: `make bootstrap` continues when user-local Homebrew auto-install fails. Non-brew installers such as `go-install` still run. Brew-only tools are reported as unavailable with a Homebrew hint. Required tools that cannot be installed another way still fail with an actionable message.
- **Doctor**: the install prompt shows `using: <command>` before the confirmation. A `$GOBIN` binary counts as a pass only when it is first on `PATH`. After `go-install`, doctor versions the managed binary and prints a `PATH`-order hint.
- **Tools**: yq is pinned to `github.com/mikefarah/yq/v4@v4.53.3` through `go-install`, so a distro `yq` from another project no longer satisfies detection.
- **Tools**: Linux minisign is report-only. goneat prints the Ubuntu/Debian and Alpine install commands instead of running sudo.

### Changed

- **CI**: runner images are fulmen-toolbox v0.5.14.
- **Dependencies**: `golang.org/x/net` v0.62.0, `golang.org/x/crypto` v0.58.0 and `golang.org/x/term` v0.47.0. x/net v0.62.0 fixes GO-2026-6860 and GO-2026-6866 and is adopted under a cooling exception that expires on 2026-11-03.

### Security

- govulncheck v1.9.0 reports GO-2026-6860, GO-2026-6866 and GO-2026-5932 as unreachable.
- GO-2026-6860 and GO-2026-6866 are fixed by `golang.org/x/net` v0.62.0.
- GO-2026-5932 is allowlisted in `.goneat/dependencies.yaml`. `golang.org/x/crypto/openpgp` is unmaintained, goneat uses the ProtonMail fork, and no fixed version exists.

### Notes

- gosec installed from a package manager reports processing errors under the Go 1.27 toolchain. The fixes are on gosec main and are not released. Use `GOTOOLCHAIN=go1.26.10` until a gosec release includes them.

## [v0.6.6] - 2026-10-21

### Changed

- **Release toolchain**: workflow toolchain pins, the `go` module line, and the repository Go minimum are 1.26.10. This includes the Go 1.26.10 standard-library fix for CVE-2026-111943 (`crypto/x509`).
- **Dependencies**: direct modules are etree v1.8.1, doublestar/v4 v4.10.3, go-runewidth v0.0.31, golang.org/x/mod v0.42.0, golang.org/x/sync v0.24.0, golang.org/x/sys v0.49.0, and golang.org/x/text v0.43.0. golang.org/x/mod v0.42.0 selects golang.org/x/tools v0.51.0. go-runewidth v0.0.31 measures regional-indicator flag emoji wider in `ascii` boxes.
- **golangci-lint**: recommended version is 2.14.0. The minimum stays 2.0.0.
- **Cooling policy**: the expired `golang.org/x/net` exception and its selection check are removed.
- **CI**: the bootstrap probe sets `GOTOOLCHAIN` to `go1.26.10`.

## [v0.6.5] - 2026-10-17

### Fixed

- **Dependencies**: Rust license inventory now matches `cargo deny list`. The expected crate set is built from the same metadata snapshot with cargo-deny's rules: features resolved from the workspace members, optional dependencies counted only when an enabled feature turns them on, dependencies under predicate-free never-true targets such as `cfg(any())` skipped, each resolved dependency matched to its manifest declaration by kind, target, name, version requirement and source, and `include-dev`/`include-build` applied as reachability. Workspaces depending on crates such as `uuid`, `time`, `zerocopy` or `rustls-pki-types` previously failed with "incomplete Rust license inventory".
- **Dependencies**: Cargo version requirements are evaluated with semver's per-operator rules, including partial versions and pre-releases.
- **Dependencies**: slash-separated crate licenses (`MIT/Apache-2.0`) are compared as OR when checked against cargo-deny's license list. The reported license is the declared expression.

### Changed

- **Dependencies**: a crate goneat expected but cargo-deny did not list is reported with the installed cargo-deny version. The `include-dev` upgrade advice appears only for cargo-deny versions below 0.20 when every missing crate is dev-only.
- **Release**: the GitHub release is created as a draft and published only after every asset and signature is verified in place. A failed check leaves it a draft.
- **Tools**: Syft 1.54.1 and Grype 0.120.1 are the minimum and recommended versions.
- **CI**: runner images are fulmen-toolbox v0.5.10.

## [v0.6.4] - 2026-10-14

### Added

- **Release signing**: the public release keys are committed in `keys/expected-fingerprints.txt`, `docs/security/release-signing-keys.asc` and `docs/security/release-minisign.pub`. `make release-verify-signatures` and the release upload read them from the release tag and need no operator trust inputs. `GONEAT_RELEASE_PIN_REF` and `GONEAT_RELEASE_TRUST=env` are explicit overrides. Signing requires the operator keys to match.
- **Release signing**: `scripts/verify-release-pgp.sh` checks a manifest signature in a throwaway keyring and requires a good, unexpired, unrevoked signature by the pinned signing subkey.

### Changed

- **Startup**: commands no longer start package manager processes to extend `PATH`. Shim directories are checked by path alone; `goneat doctor` still reports manager versions. `goneat version` drops from about 210 ms to about 25 ms with common package managers installed. A mise or scoop shim directory that exists is added even when the manager is not on `PATH`; shim directories are appended.
- **CI**: runner images are fulmen-toolbox v0.5.9. CI checks the committed release keys and runs the fixture-key signature tests.

### Fixed

- **Tools**: version detection reads tool-prefixed versions such as `jq-1.8.1` and `jq-1.7.1-apple`. Prerelease suffixes are kept.

## [v0.6.3] - 2026-10-12

### Fixed

- **Security**: gosec and govulncheck run only when the repository contains a Go module that is not ignored. In Rust, TypeScript, Python and other non-Go repositories they are reported as not applicable instead of failing the security category.
- **Security**: running `assess` from a subdirectory of a Go module now finds the module root. govulncheck previously failed with no module found. govulncheck findings now report the absolute path of `go.mod`, as gosec findings already report absolute paths.
- **Security**: scoped govulncheck runs, including the pre-commit hook, no longer pass directories without Go files as package patterns. A staged change to Go code together with documentation in other directories previously failed the security category. When no selected directory contains Go files, govulncheck scans the module.
- **Security**: GO-2026-5932 inventory classification accepts stamped govulncheck releases from v1.1.4 up to, but not including, v1.10.0, as well as unstamped `v0.0.0` builds. Later releases fail closed until they are checked. A failed classification names the first condition that did not hold.

### Changed

- **Security**: when gosec cannot read package data from the active Go toolchain, the security category names the gosec version, the `golang.org/x/tools` version it was built with, and the remedies. The category still fails. See the Go toolchain guide for an interim gosec pin for Go 1.27.
- **Startup**: embedded schemas compile on first use instead of at process start. Every command previously compiled all bundled schemas during package initialization (about 0.7 s); `validate data` with `--schema-file` drops from about 0.9 s to about 0.2 s per call.
- **Dependencies**: `github.com/go-git/go-git/v5` v5.19.3, `github.com/go-git/go-billy/v5` v5.9.2, `github.com/ProtonMail/go-crypto` v1.5.2, and `github.com/pjbgf/sha1cd` v0.7.0. `github.com/klauspost/cpuid/v2` is no longer required. `golang.org/x/sys` moves from indirect to direct. PDR-0001 records the indirect requirements kept as version floors.

## [v0.6.2] - 2026-10-09

### Changed

- **Release toolchain**: workflow toolchain pins are Go 1.26.9. The module language line stays `go 1.26.0`.
- **Selected Go modules**: `golang.org/x/net` v0.60.0, `golang.org/x/crypto` v0.57.0, `golang.org/x/sys` v0.48.0, and `golang.org/x/text` v0.42.0. Selected `golang.org/x/term` changes from v0.45.0 to v0.46.0. `go.sum` retains the v0.45.0 checksums and includes the v0.46.0 go.mod checksum. `go.mod` does not require `golang.org/x/term` directly.
- **Indirect requirements added**: `cloud.google.com/go` v0.26.0, `cloud.google.com/go/compute/metadata` v0.3.0, `github.com/golang/glog` v1.2.4, `github.com/yuin/goldmark` v1.7.17, and `golang.org/x/oauth2` v0.27.0.
- **`golang.org/x/mod`**: v0.41.0 moves from indirect to direct.
- **Cooling selection**: The cooling policy exception for golang.org/x/net is in effect through 2026-10-16T00:00:00Z.
- **Cooling selection check**: While the cooling window is active, `scripts/check-cooling-selection.py` requires the selected `golang.org/x/net` module to be v0.60.0 and indirect.
- **Release archives**: v0.6.2 archives are Darwin ARM64, Linux amd64, Linux ARM64, Windows amd64, and Windows ARM64. Windows ARM64 is a native executable. There is no Darwin amd64 archive. Darwin amd64 downloads end at v0.6.1.

### Fixed

- **Scanner execution**: assessments retain scanner failures, release-asset results, and hook diagnostics. Native command output is captured as bytes.
