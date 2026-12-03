# Goneat v0.6.10 — Release Identity and Dependency Updates

**Release Date**: 2026-12-03
**Status**: Stable

## What Changed

- **canonprims v0.1.5.** The upstream standalone binary is now named `canonprims`. goneat's `canon` subcommand and its output are unchanged.
- **CI runner images** use digest-pinned fulmen-toolbox v0.5.16 references.
- **Release public identity** follows [3leaps/crucible PDR-0008](https://github.com/3leaps/crucible/blob/main/docs/decisions/PDR-0008-release-public-identity-in-tree.md). The committed minisign pin is `docs/security/goneat-minisign.pub`. `keys/expected-fingerprints.ndjson` and `config/release/tagger-identity.txt` are committed beside the existing pins. decernor derives and verifies the fingerprint anchors. The tag workflow checks each tag against the pin committed in the tagged commit, in a read-only job, before the build.
- **Published asset names are unchanged.** The release keys are still published as `fulmenhq-release-signing-key.asc` and `fulmenhq-release-minisign.pub`, and each is byte-identical to the file committed at the tag.

## Security

The selected module graph requires `go.opentelemetry.io/otel`, `otel/sdk`, `otel/trace` and `otel/metric` v1.47.0, the fixed version for GO-2026-6975 and GHSA-q7gw-24fr-5p69. These modules arrive through the embedded policy engine; neither advisory is reachable from goneat code.

The existing GO-2026-5932 not-imported exception is unchanged. No vulnerability suppression is added in this release.

## Upgrading

No user action is required. Building from source or with `go install` still requires **Go 1.26.11 or later**.

Maintainers who build releases from a clone: release targets take the checker from `GONEAT_DECERNOR_BIN` (absolute path, decernor 0.1.8 or newer) and the tag from `GONEAT_RELEASE_TAG`. `GONEAT_MINISIGN_PUB`, `GONEAT_RELEASE_TRUST`, `GONEAT_RELEASE_PIN_REF` and `make release-export-minisign-key` are removed.

v0.6.10 release archives are Darwin ARM64, Linux amd64, Linux ARM64, Windows amd64, and Windows ARM64. Darwin amd64 downloads end at v0.6.1. Verify downloads as described in [Verifying a release](https://github.com/fulmenhq/goneat/blob/v0.6.10/docs/security/README.md#verifying-a-release), with `GONEAT_RELEASE_TAG=v0.6.10`.
