# Goneat v0.6.13 — Reusable Offline Schema Resources, Dependency Refresh & SBOM Tool Floors

**Release Date**: 2026-12-31
**Status**: Stable

## What Changed

### Reusable Offline Schema Validator API

- **`pkg/schema.NewValidatorFromBytesWithOptions(root []byte, opts CompileOptions)`**: compiles a root schema (JSON or YAML) with an optional explicit `BaseURL` and fixed in-memory JSON `[]Resource` documents once into a reusable `*Validator` with zero network or filesystem access. Zero options behave identically to `NewValidatorFromBytes`.
- **Warm validation performance**: eliminates per-record root preparation and resource hashing. In warm benchmarks against a 1 MiB referenced document, reusable `NewValidatorFromBytesWithOptions` validates in ~2.9 µs/op (21 allocs/op) versus ~520.7 µs/op (50 allocs/op) on `ValidateFromBytesWithIDIndex`, keeping per-record work independent of unused resource bytes.
- **Typed missing-document reporting (`(*AdmissionError).MissingResourceURL()`)**: returns `(url, true)` with the resolved absolute document URI (without fragment) when the closed loader encounters an absent referenced document, and `("", false)` for missing local pointers/anchors, malformed or prohibited URIs, invalid bytes, conflicting IDs, limits, and unsupported dialects. Formatted admission errors redact userinfo, query, and fragment components while preserving exact `MissingResourceURL()` output and `errors.As` traversal.
- **Identity & admission hardening**: rejects nonempty fragments in document keys, validates RFC 3986 path/query/opaque URI components, rejects nested and relative `$id` collisions against admitted resources (preserving dialect-aware traversal so `$id` in `examples` remains inert, and preserving ordinary relative root `$id` declarations under the default synthetic base), and hardens `json-schema.org` reserved-host checks against ports and trailing dots.
- **Offline verification**: verified across all five embedded JSON Schema drafts (`draft-04`, `draft-06`, `draft-07`, `2019-09`, `2020-12`) with both an HTTP transport tripwire and a Linux `arm64` `strace` socket trace showing zero outbound network syscalls.

### Dependencies, Crucible & SBOM Tools

- **Go dependencies**: updated `3leaps/canonprims` (`v0.2.1`), `3leaps/sysprims` (`v0.7.3`), `go-git/v5` (`v5.19.5`), `open-policy-agent/opa` (`v1.23.3`), `spf13/pflag` (`v1.1.0`), `golang.org/x/{mod,net,sys,text}`, and transitive `golang.org/x/crypto` (`v0.61.0`). Removed expired cooling exceptions for `golang.org/x/net` and `golang.org/x/crypto` from `.goneat/dependencies.yaml`. `govulncheck ./...` reports zero vulnerabilities and `goneat dependencies --licenses --cooling` passes with zero violations.
- **Crucible SSOT (`v0.5.1`)**: synced `fulmenhq/crucible` from `v0.5.0` to `v0.5.1` (adding the Tabular Exchange Standard v0.1.0 schemas, vectors, and fixtures) along with embedded mirrors.
- **Syft `1.58.0` and Grype `0.124.0`**: raised minimum and recommended SBOM tool versions in `.goneat/tools.yaml` and embedded foundation defaults.
- **Documentation**: refreshed `goneat canon` defaults attribution to `canonprims v0.2.1` (limits unchanged).

## Upgrading

Building from source or with `go install` requires **Go 1.26.12 or later**. Use `GOTOOLCHAIN=go1.26.12` for release builds and pre-push checks.

If you have an older managed `syft` or `grype` directory under `~/.goneat/tools/bin/`, remove it or run `goneat doctor tools --scope sbom --install` so the minimum versions (`syft 1.58.0`, `grype 0.124.0`) are satisfied.

v0.6.13 release archives are Darwin ARM64, Linux amd64, Linux ARM64, Windows amd64, and Windows ARM64. Verify downloads as described in [Verifying a release](https://github.com/fulmenhq/goneat/blob/v0.6.13/docs/security/README.md#verifying-a-release), with `GONEAT_RELEASE_TAG=v0.6.13`.
