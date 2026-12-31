#!/usr/bin/env bash
# Adds the icon, and the version to the file names, then writes SHA256SUMS with two signatures by the
# same key: SHA256SUMS.sig for the app, and SHA256SUMS.sshsig for ssh-keygen. Windows comes
# with ssh-keygen, but not with an openssl that can check the first.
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

# The same key, as ssh-keygen writes it.
raw_pub() { openssl pkey -pubin -in "$pub" -outform DER | tail -c 32; }
ssh_pub_blob() { printf '\0\0\0\013ssh-ed25519\0\0\0\040' && raw_pub; }
ssh_pub="ssh-ed25519 $(ssh_pub_blob | base64 -w 0)"
for script in install.sh install.ps1; do
  if ! grep -qF -- "$ssh_pub" "$root/$script"; then
    echo "$script does not contain the key in build/release.pub, as $ssh_pub" >&2
    exit 1
  fi
done

umask 077
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
printf '%s\n' "$RELEASE_KEY" >"$tmp/key.pem"

cd "$dir"
# Windows is not released for now, see .github/workflows/build.yml.
# for file in foxterm-{linux,windows}-{amd64,arm64}.tar.gz; do
for file in foxterm-linux-{amd64,arm64}.tar.gz; do
  mv -- "$file" "foxterm-$tag-${file#foxterm-}"
done
# Not in the archives: the updater only accepts archives with a single file.
install -m 644 "$root/build/logo.svg" "foxterm-$tag.svg"
sha256sum -- *.tar.gz *.svg >"$tmp/SHA256SUMS"
# Many versions of ssh-keygen, such as 9.6 in Ubuntu 24.04, cannot read an Ed25519 key in PEM. So the
# key is written in the format of OpenSSH, without encryption. Its parts always have these lengths:
# https://github.com/openssh/openssh-portable/blob/master/PROTOCOL.key
{
  echo "-----BEGIN OPENSSH PRIVATE KEY-----"
  {
    printf 'openssh-key-v1\0\0\0\0\004none\0\0\0\004none\0\0\0\0\0\0\0\001\0\0\0\063'
    ssh_pub_blob
    # Two equal check numbers, the public key, the private key with the public key again, an empty
    # comment, and padding.
    printf '\0\0\0\210\0\0\0\0\0\0\0\0'
    ssh_pub_blob
    printf '\0\0\0\100'
    openssl pkey -in "$tmp/key.pem" -outform DER | tail -c 32
    raw_pub
    printf '\0\0\0\0\001\002\003\004\005'
  } | base64 -w 70
  echo "-----END OPENSSH PRIVATE KEY-----"
} >"$tmp/key"
# ssh-keygen always writes to SHA256SUMS.sig, so this comes first.
ssh-keygen -q -Y sign -f "$tmp/key" -n foxterm "$tmp/SHA256SUMS"
mv "$tmp/SHA256SUMS.sig" "$tmp/SHA256SUMS.sshsig"
openssl pkeyutl -sign -rawin -inkey "$tmp/key.pem" -in "$tmp/SHA256SUMS" -out "$tmp/SHA256SUMS.sig"
# These fail if RELEASE_KEY does not belong to build/release.pub.
openssl pkeyutl -verify -rawin -pubin -inkey "$pub" -in "$tmp/SHA256SUMS" -sigfile "$tmp/SHA256SUMS.sig"
echo "foxterm $ssh_pub" >"$tmp/signers"
ssh-keygen -Y verify -f "$tmp/signers" -I foxterm -n foxterm -s "$tmp/SHA256SUMS.sshsig" <"$tmp/SHA256SUMS"
install -m 644 "$tmp/SHA256SUMS" "$tmp/SHA256SUMS.sig" "$tmp/SHA256SUMS.sshsig" .
