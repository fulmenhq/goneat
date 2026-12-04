# Goneat v0.6.11 — shfmt 3.15.0, Hook and Assess Fixes

**Release Date**: 2026-12-04
**Status**: Stable

## What Changed

- **shfmt 3.15.0 is the recommended version** (was 3.13.1). `goneat doctor tools --install` installs `mvdan.cc/sh/v3/cmd/shfmt@v3.15.0` instead of `@latest`. shfmt 3.15.0 indents continuation lines inside `[[ ... ]]` and brace groups after `||` differently from 3.13.1, and no `.editorconfig` setting reconciles the two, so developer hosts and CI runners should use the same version. A host on an older shfmt gets a `doctor tools` warning, not a failure.
- **Hook commands run once.** `format` and `dependencies` commands in `.goneat/hooks.yaml` previously re-entered hook mode instead of running the command, without end. They now run once as a child goneat process. The manifest timeout or an interrupt stops the child and its process tree, and hook mode refuses to run inside a hook command (`GONEAT_HOOK_CHILD`).
- **Assess checks Markdown and JSON.** The `format` category now applies the same checks as `goneat format --check` to Markdown and JSON files, as it already did for YAML. Drift is reported as `markdown-format` / `json-format` at medium severity, and invalid JSON as `json-syntax`. With `--fix` (`--mode fix`), assess also rewrites Markdown and JSON files.
- **Release key pin** `docs/security/release-signing-keys.asc` holds the primary key and the signing subkey only. The primary key and signing subkey are unchanged, so the fingerprint anchors are unchanged.

## Upgrading

shfmt v3.15.0 was published 2026-12-01, so it is inside the cooling window. With the default policy (7-day minimum age, 3-day grace period), `goneat doctor tools --install` refuses to install it until about 2026-12-05 in repositories without a cooling exception; repositories with a stricter policy wait longer. To install sooner, add a tool-specific `cooling` block with an exception for `shfmt` to the shfmt entry in `.goneat/tools.yaml` (goneat's own `.goneat/tools.yaml` shows the shape), or install it directly with `go install mvdan.cc/sh/v3/cmd/shfmt@v3.15.0`.

Repositories that set `lint.shell.shfmt.fix: true` in `.goneat/assess.yaml` rewrite scripts during assess. Set it to `false` to have assess report formatting drift instead.

Building from source or with `go install` still requires **Go 1.26.11 or later**.

v0.6.11 release archives are Darwin ARM64, Linux amd64, Linux ARM64, Windows amd64, and Windows ARM64. Darwin amd64 downloads end at v0.6.1. Verify downloads as described in [Verifying a release](https://github.com/fulmenhq/goneat/blob/v0.6.11/docs/security/README.md#verifying-a-release), with `GONEAT_RELEASE_TAG=v0.6.11`.
