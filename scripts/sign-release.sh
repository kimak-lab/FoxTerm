#!/usr/bin/env bash
# Adds the icon, and the version to the file names, then writes SHA256SUMS and SHA256SUMS.sig.
# Usage: RELEASE_KEY="$(cat release.pem)" scripts/sign-release.sh v1.2.3 <folder>
#
# The version is in the signed file names, so that the files of an old release
# cannot be offered as a new one.
set -euo pipefail

tag="$1" dir="$2"
root="$(cd "$(dirname "$0")/.." && pwd)"
pub="$root/build/release.pub"
: "${RELEASE_KEY:?RELEASE_KEY is empty: store the private key in the release environment}"
if [[ "$(<"$root/install.sh")" != *"$(<"$pub")"* ]]; then
  echo "install.sh does not contain the key in build/release.pub" >&2
  exit 1
fi

umask 077
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$RELEASE_KEY" >"$tmp/key.pem"

cd "$dir"
for file in ai-cli-interactive-linux-*.tar.gz; do
  mv -- "$file" "ai-cli-interactive-$tag-${file#ai-cli-interactive-}"
done
# Not in the archives: the updater only accepts archives with a single file.
install -m 644 "$root/build/logo.svg" "ai-cli-interactive-$tag.svg"
sha256sum -- *.tar.gz *.svg >"$tmp/SHA256SUMS"
openssl pkeyutl -sign -rawin -inkey "$tmp/key.pem" -in "$tmp/SHA256SUMS" -out "$tmp/SHA256SUMS.sig"
# Fails if RELEASE_KEY does not belong to build/release.pub.
openssl pkeyutl -verify -rawin -pubin -inkey "$pub" -in "$tmp/SHA256SUMS" -sigfile "$tmp/SHA256SUMS.sig"
install -m 644 "$tmp/SHA256SUMS" "$tmp/SHA256SUMS.sig" .
