# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

> **Note**: This changelog keeps the latest 10 releases for readability. For older releases, see `docs/releases/` archive.

## [Unreleased]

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

## [v0.6.1] - 2026-09-28

### Added

- **Rust formatting**: `goneat format` and `goneat assess --categories format` run `cargo fmt --all` for the containing Cargo workspace (check mode: `cargo fmt --all -- --check -l`, one issue per unformatted file). Configure with `format.rust.enabled` / `format.rust.toolchain` in `.goneat.yaml`. When Rust is in scope, a missing cargo or rustfmt fails both commands; opt out with `format.rust.enabled: false` (or `--ignore-missing-tools` on `goneat format`, except for a configured toolchain). `assess <target>` reads the target's `.goneat.yaml`; when Rust is in scope, an invalid project config fails the check with the file path instead of falling back to defaults.
- **Clippy configuration**: `lint.rust.clippy` in `.goneat/assess.yaml` sets toolchain, `all_targets`, `all_features`, `features`, `no_default_features`, `locked`, `packages` and `targets` (one run per target triple, duplicate findings merged). Values are passed as separate arguments and option-shaped values are rejected. Defaults are unchanged.

### Changed

- **Minimum Go is now 1.26**: `go.mod` declares `go 1.26.0` (was `1.25.0`), required by `golang.org/x/crypto` v0.56.0. Building from source or via `go install` needs Go 1.26 or later; release binaries are built with Go 1.26.6+. `.goneat/tools.yaml` Go minimum raised to 1.26.0, and the cloud bootstrap `GOTOOLCHAIN` default is now `go1.26.6`.
- **Dependency refresh**: `open-policy-agent/opa` 1.18.2 → 1.20.2 (selects `grpc` 1.83.2, `oras-go` 2.6.2, OpenTelemetry 1.46.0, `klauspost/compress` 1.19.1), `golang.org/x/mod` 0.38.0 → 0.41.0, `golang.org/x/sync` 0.22.0 → 0.23.0, `golang.org/x/text` 0.40.0 → 0.42.0, `stretchr/testify` 1.11.1 → 1.12.1.
- **Recommended tool pins**: Go 1.26.5 → 1.26.6, `cargo-deny` 0.16.0 → 0.20.2, `cargo-audit` 0.21.0 → 0.22.2 (shared defaults, repository tools config, and the Rust example).

### Fixed

- **Linked Git worktrees**: repository state is now read correctly in worktrees created with `git worktree add` (attached or detached HEAD), where previously every tracked file could appear uncommitted or status failed with "object not found". This affects `assess` repo-status and release-phase maturity, `dates`, and `goneat version propagate` guards. A failure to read git state is a distinct high `git-status-error` finding in repo-status and maturity; maturity previously skipped its release-phase clean-tree check in that case. `dates` now runs its impossible-chronology check in linked worktrees, where it was silently skipped, and reports when the check cannot run. `version propagate` no longer blocks a clean linked worktree as dirty.
- **Clippy fails closed**: a non-zero Cargo exit now fails the lint category (manifest or dependency errors, build-script failures, missing toolchain or target), with Cargo's stderr tail. Diagnostics parsed before the failure are kept. goneat disables rustup auto-install for these runs.
- **biome fails closed; cargo-audit failures are diagnosed**: a timeout, a killed process, or a non-zero exit that the report does not explain is now an error instead of a clean result. For biome (lint, format check, config check), any `internalError` diagnostic (such as an unreadable or missing file) fails the run even at exit 0. A non-zero exit is accepted only with ordinary diagnostics, or when biome reports that every selected path is ignored by its own configuration. `format --write` failures are reported. For cargo-audit, the JSON must contain a vulnerabilities section, and a non-zero exit must come with advisories; otherwise the run is reported as a scanner error, which, like other security scanner errors, is logged and does not fail the category.
- **assess config root**: `.goneat/assess.yaml` schema now rejects unknown top-level keys (the root `additionalProperties: false` was nested under `properties`). The loader warns once per run about each unknown top-level key and ignores it, keeping the other sections. The warning names where the key belongs: a legacy `rust:` block moves to `format.rust` (`.goneat.yaml`) and `lint.rust.clippy`. A top-level `format:` block in `assess.yaml` has never been read; formatter options belong in the project `.goneat.yaml` and exclusions in `.goneatignore`.
- **Invalid assess config fails closed**: if `.goneat/assess.yaml` exists but cannot be read, parsed or validated (for example a wrong value type under `lint` or `typecheck`), the lint and typecheck categories now fail with the file path and the offending keys, in human and JSON output, instead of warning and running every check with defaults. A missing file still means defaults (a dangling symlink counts as present and fails), and unknown top-level keys are still warned about and ignored. Categories that do not read `assess.yaml` are unaffected.
- **Hooks fail on category errors**: `goneat assess --hook` now fails when a category ends in `error` status (it could not complete, for example invalid assess config, a missing required Rust tool, or a Cargo failure), as a direct `goneat assess` already did. Previously a hook passed unless a completed finding reached the `--fail-on` threshold. Thresholds for completed findings are unchanged.
- **yamllint strict warnings**: in strict mode (the default), yamllint exits 2 when it reports only warnings. The lint category now reports those warnings as findings instead of failing with "yamllint failed: exit status 2". Other non-zero exits still fail the category, and so does a findings exit (1, or 2 under `--strict`) unless stderr is empty and every output line is a parsable finding.
- **Missing shfmt skips**: when shfmt is not installed and shell files are in scope, shell format lint is now skipped, as it already is for shellcheck, actionlint and checkmake. Previously it failed the lint category with "shfmt execution failed".
- **Lint runs without golangci-lint**: the lint category no longer disappears when `golangci-lint` is not installed. Only Go lint is skipped, with a note in the report; clippy, ruff, biome, shell, YAML, GitHub Actions and Makefile linting still run. Previously `assess --categories lint` and hooks ran none of them on such machines.
- **Security runs any applicable scanner**: the security category no longer requires gosec or govulncheck to be installed; a Cargo project with only cargo-audit or cargo-deny is now assessed by them.
- **Requested categories are always reported**: a category named in `--categories` or a hook that cannot run here (for example `security` when no applicable scanner is installed) now appears as `skipped` with a `reason` in human and JSON output, instead of being left out silently.
- **Unknown category names fail**: an unrecognized name in `--categories` or a hook's category list (for example a misspelling) now fails the run before anything is assessed, and the error lists the valid names. Previously it was ignored, and a list of only unknown names ran nothing and passed. `goneat hooks validate` warns about unknown names too.
- **License audit fails closed**: `make license-audit` and `make license-inventory` now fail when `go-licenses` exits with an error or returns an empty inventory, instead of reporting success. A `go-licenses` binary built with a different Go toolchain than the active one is the usual cause; the error message names the reinstall command.

### Security

- **go-git** 5.19.1 → 5.19.2 and **go-billy** 5.9.0 → 5.9.1: fixes GO-2026-6213 (worktree symlink following) and GO-2026-6214 (ref-name path traversal).
- **golang.org/x/crypto** 0.54.0 → 0.56.0: fixes SSH denial-of-service advisories GO-2026-6354 and GO-2026-6355.
- Module-graph advisories in `grpc`, `oras-go`, `x/mod`, OpenTelemetry and `klauspost/compress` are resolved by the updates above.

## [v0.6.0] - 2026-09-01

### Added

- **Rust crates.io cooling**: `goneat dependencies` now wires crates.io registry cooling for Rust dependencies — crates.io publish age is attached as cooling metadata for registry-sourced crates only, with `age_unknown`/`registry_error` metadata for non-registry sources (#28).

### Changed

- **CI tools runner pin (Go 1.26.6)**: `.github/workflows/ci.yml` container jobs now use `ghcr.io/fulmenhq/goneat-tools-runner-glibc:v0.5.4` (was `:v0.5.1`) at all three sites. That image is the fulmen-toolbox v0.5.4 content cut: Go 1.26.6 (clears the Go-stdlib HIGH advisory cluster in in-runner-built binaries), node 22.23.2, glibc jq 1.8.2, and the musl openssl 3.5.8-r0 security pins. The `go 1.25.0` module floor is unchanged — runner toolchain and language compatibility stay decoupled.
- **Cloud bootstrap pins**: repository-managed Cursor Cloud Agent environment added (#29); bootstrap tool versions pinned to recommended pins (#31); `GOTOOLCHAIN` pin raised to `go1.25.8` for gosec (#32).
- **Cloud agent install hardening**: `scripts/cloud-agent-install.sh` now verifies the shellcheck release tarball against arch-specific SHA256 pins (x86_64/aarch64) before install, and `ensure_go` performs a best-effort version compare that WARNs (never fails the host) when an already-installed tool does not match its pin. Tool pins remain install-time; version comparison at run time is advisory.
- **MPL-2.0 exception renewed**: the `filepath-securejoin` exception (transitive via go-git/go-billy) is renewed through 2027-03-31 with unchanged conditions (unmodified dependency only); removal/refactor of the go-git path is tracked for a future v0.6.x release.

### Fixed

- **YAML format precedence**: format targeting now honors explicit `--files` over YAML precedence fixtures (#30).
- **Lint**: removed an unnecessary guard around `delete` in `pkg/dependencies/rust_cooling.go`; `make lint` is clean.
