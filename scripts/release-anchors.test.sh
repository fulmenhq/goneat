#!/usr/bin/env bash
# Anchor controls (3leaps/crucible PDR-0008 §2.2; EPR-0002): derivation reads
# the committed exports, preserves decernor's records byte-for-byte and never
# overwrites; verification refuses anchors that do not match the exports, in
# both the current and the legacy layout. Throwaway keys only.
set -euo pipefail
# shellcheck source=scripts/release-test-fixture.sh
source "$(dirname "$0")/release-test-fixture.sh"
decernor="$(fixture_decernor)"
repo="$fixture_dir/repo"
read -r _ subkey _ < <(fixture_keys "$fixture_dir/gpg")
fixture_repo "$repo" v1.2.3
mkdir -p "$repo/docs/security" "$repo/config/release"
gpg --homedir "$fixture_dir/gpg" --batch --armor --export-options export-minimal --export "$subkey!" \
	>"$repo/docs/security/release-signing-keys.asc"
fixture_minisign_pub "$repo/docs/security/goneat-minisign.pub" 1
printf '%s\n' "$fixture_tagger" >"$repo/config/release/tagger-identity.txt"
fixture_commit "$repo" pins
insert() { (cd "$repo" && GONEAT_DECERNOR_BIN="$decernor" ./scripts/release-insert-anchors.sh); }
verify_at() {
	local out
	out="$(mktemp -d "$fixture_dir/pins.XXXXXX")"
	(cd "$repo" && GONEAT_DECERNOR_BIN="$decernor" ./scripts/release-verify-anchors.sh "$1" "$out" "${@:2}")
}

# The checker is required before anything is derived.
(cd "$repo" && expect_fail_with 'GONEAT_DECERNOR_BIN is required' env -u GONEAT_DECERNOR_BIN \
	DECERNOR_BIN="$decernor" ./scripts/release-insert-anchors.sh)
[[ ! -e "$repo/keys/expected-fingerprints.txt" ]]

# The exports come from the committed tree: an uncommitted change is ignored.
fixture_minisign_pub "$repo/docs/security/goneat-minisign.pub" 2
insert >/dev/null 2>&1
git -C "$repo" checkout -q -- docs/security/goneat-minisign.pub
committed_pub="$fixture_dir/committed.pub"
git -C "$repo" cat-file blob HEAD:docs/security/goneat-minisign.pub >"$committed_pub"
"$decernor" fingerprint verify --anchors "$repo/keys/expected-fingerprints.txt" \
	--anchors-ndjson "$repo/keys/expected-fingerprints.ndjson" \
	--gpg "$repo/docs/security/release-signing-keys.asc" --minisign "$committed_pub" >/dev/null 2>&1

# The NDJSON is decernor's own record lines, byte-for-byte.
"$decernor" fingerprint "$repo/docs/security/release-signing-keys.asc" --class public --kind gpg \
	--format ndjson --path-mode none --gpg-role primary >"$fixture_dir/expected.ndjson"
"$decernor" fingerprint "$committed_pub" --class public --kind minisign --format ndjson --path-mode none |
	grep -F '"fingerprint_scheme":"minisign-public-blob-sha256-v1"' >>"$fixture_dir/expected.ndjson"
cmp "$fixture_dir/expected.ndjson" "$repo/keys/expected-fingerprints.ndjson"
echo '[ok] anchors derived by decernor from the committed exports'

# Existing anchors are never overwritten.
cp "$repo/keys/expected-fingerprints.txt" "$fixture_dir/before.txt"
expect_fail_with 'never overwritten' insert
cmp "$fixture_dir/before.txt" "$repo/keys/expected-fingerprints.txt"
fixture_commit "$repo" anchors
good="$(git -C "$repo" rev-parse HEAD)"
verify_at "$good" >/dev/null 2>&1
echo '[ok] existing anchors are never overwritten; committed anchors verify'

# Anchors that do not match the exports are refused.
fixture_minisign_pub "$repo/docs/security/goneat-minisign.pub" 3
fixture_commit "$repo" swap-minisign
expect_fail_with 'differ from their anchors' verify_at HEAD
git -C "$repo" checkout -q "$good" -- docs/security/goneat-minisign.pub
sed 's/^minisign .*/minisign 0000000000000000000000000000000000000000000000000000000000000000/' \
	"$fixture_dir/before.txt" >"$repo/keys/expected-fingerprints.txt"
fixture_commit "$repo" edit-text-anchor
expect_fail_with 'differ from their anchors' verify_at HEAD
git -C "$repo" checkout -q "$good" -- keys
fixture_commit "$repo" restore
verify_at HEAD >/dev/null 2>&1
echo '[ok] mismatched exports and edited text anchors are refused'

# A pin read from the working tree never rescues the committed one.
fixture_minisign_pub "$repo/docs/security/goneat-minisign.pub" 4
fixture_commit "$repo" swap-again
git -C "$repo" checkout -q "$good" -- docs/security/goneat-minisign.pub
expect_fail_with 'differ from their anchors' verify_at HEAD
git -C "$repo" reset -q --hard "$good"
echo '[ok] the working tree is not consulted'

# Layout rules: one minisign pin per commit, the current layout needs its
# records and tagger identity, and a commit without a pin is refused.
git -C "$repo" mv docs/security/goneat-minisign.pub docs/security/release-minisign.pub
git -C "$repo" rm -q keys/expected-fingerprints.ndjson config/release/tagger-identity.txt
fixture_commit "$repo" legacy-layout
legacy="$(git -C "$repo" rev-parse HEAD)"
# The legacy layout is accepted only for v0.6.4..v0.6.9, named and resolving
# to the commit; anything else carrying it is refused.
expect_fail_with 'only tags v0.6.4 through v0.6.9' verify_at "$legacy"
git -C "$repo" tag v0.6.10 "$legacy"
expect_fail_with 'only tags v0.6.4 through v0.6.9' verify_at "$legacy" v0.6.10
git -C "$repo" tag v0.6.8 "$good"
expect_fail_with 'does not resolve to' verify_at "$legacy" v0.6.8
git -C "$repo" tag v0.6.9 "$legacy"
grep -q 'legacy layout' < <(verify_at "$legacy" v0.6.9)
cp "$repo/docs/security/release-minisign.pub" "$repo/docs/security/goneat-minisign.pub"
fixture_commit "$repo" both-pins
expect_fail_with 'carries both' verify_at HEAD
git -C "$repo" rm -q docs/security/goneat-minisign.pub
fixture_minisign_pub "$repo/docs/security/release-minisign.pub" 5
fixture_commit "$repo" legacy-mismatch
git -C "$repo" tag v0.6.7 HEAD
expect_fail_with 'differ from their anchors' verify_at HEAD v0.6.7
git -C "$repo" rm -q docs/security/release-minisign.pub
fixture_commit "$repo" no-pin
expect_fail_with 'carries no committed minisign pin' verify_at HEAD
git -C "$repo" reset -q --hard "$good"
git -C "$repo" rm -q keys/expected-fingerprints.ndjson
fixture_commit "$repo" no-records
expect_fail_with 'expected-fingerprints.ndjson required' verify_at HEAD
git -C "$repo" reset -q --hard "$good"
git -C "$repo" rm -q config/release/tagger-identity.txt
fixture_commit "$repo" no-tagger
expect_fail_with 'tagger-identity.txt required' verify_at HEAD
echo '[ok] layout controls passed (legacy verifies only for v0.6.4..v0.6.9; both, neither, missing records or tagger refused)'

# The OpenPGP pin is one primary and exactly one signing subkey. An extra
# encryption-only subkey is accepted only for the tags that shipped one
# (v0.6.4..v0.6.10), named and resolving to the commit.
git -C "$repo" reset -q --hard "$good"
gpg_listing() { gpg --homedir "$fixture_dir/gpg" --batch --with-colons --with-subkey-fingerprint --list-keys 2>/dev/null; }
primary="$(gpg_listing | awk -F: '$1=="fpr" {print $10; exit}')"
gpg --homedir "$fixture_dir/gpg" --batch --pinentry-mode loopback --passphrase '' \
	--quick-add-key "$primary" cv25519 encr 1d >/dev/null 2>&1
enc="$(gpg_listing | awk -F: '$1=="sub" {s=1; cap=$12; next} s && $1=="fpr" {if (cap ~ /e/) print $10; s=0}')"
other_signing="$(gpg_listing | awk -F: -v used="$subkey" '$1=="sub" {s=1; cap=$12; next} s && $1=="fpr" {if (cap ~ /s/ && $10 != used) print $10; s=0}')"
[[ -n "$enc" && -n "$other_signing" ]]
gpg --homedir "$fixture_dir/gpg" --batch --armor --export-options export-minimal --export "$subkey!" "$enc!" \
	>"$repo/docs/security/release-signing-keys.asc"
fixture_commit "$repo" encryption-subkey
with_enc="$(git -C "$repo" rev-parse HEAD)"
expect_fail_with 'exactly one subkey, the signing subkey' verify_at "$with_enc"
git -C "$repo" tag -f v0.6.10 "$with_enc" >/dev/null
grep -q 'current layout' < <(verify_at "$with_enc" v0.6.10)
git -C "$repo" tag v0.6.11 "$with_enc"
expect_fail_with 'exactly one subkey, the signing subkey' verify_at "$with_enc" v0.6.11
git -C "$repo" tag -f v0.6.10 "$good" >/dev/null
expect_fail_with 'exactly one subkey, the signing subkey' verify_at "$with_enc" v0.6.10
gpg --homedir "$fixture_dir/gpg" --batch --armor --export-options export-minimal --export "$subkey!" "$other_signing!" \
	>"$repo/docs/security/release-signing-keys.asc"
fixture_commit "$repo" two-signing-subkeys
git -C "$repo" tag -f v0.6.10 HEAD >/dev/null
expect_fail_with 'exactly one signing subkey' verify_at HEAD v0.6.10
# Even at an excepted tag, the extra subkey must be encryption-only.
gpg --homedir "$fixture_dir/gpg" --batch --pinentry-mode loopback --passphrase '' \
	--quick-add-key "$primary" ed25519 auth 1d >/dev/null 2>&1
auth="$(gpg_listing | awk -F: '$1=="sub" {s=1; cap=$12; next} s && $1=="fpr" {if (cap == "a") print $10; s=0}')"
[[ -n "$auth" ]]
gpg --homedir "$fixture_dir/gpg" --batch --armor --export-options export-minimal --export "$subkey!" "$auth!" \
	>"$repo/docs/security/release-signing-keys.asc"
fixture_commit "$repo" authentication-subkey
git -C "$repo" tag -f v0.6.10 HEAD >/dev/null
expect_fail_with 'neither the signing subkey nor encryption-only' verify_at HEAD v0.6.10
git -C "$repo" reset -q --hard "$good"
echo '[ok] pin subkey controls passed (one signing subkey; encryption subkey only for v0.6.4..v0.6.10 tags)'

# A missing committed export fails before any write.
git -C "$repo" reset -q --hard "$good"
rm -rf "$repo/keys"
git -C "$repo" rm -q -r --cached keys
git -C "$repo" rm -q docs/security/goneat-minisign.pub
fixture_commit "$repo" drop-pub
expect_fail_with 'committed regular file' insert
[[ ! -e "$repo/keys/expected-fingerprints.txt" ]]
echo '[ok] anchor controls passed'
