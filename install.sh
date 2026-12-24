#!/usr/bin/env bash
# Installs or updates ai-cli-interactive from GitHub Releases, for the current user only.
#
#   curl -fsSL https://raw.githubusercontent.com/kimak-lab/ai-cli-interactive/main/install.sh | bash
#
# Options, as environment variables:
#   VERSION      release to install, such as v1.2.3 (default: the latest)
#   INSTALL_DIR  where to put the binary (default: ~/.local/bin)
set -euo pipefail

releases="https://github.com/kimak-lab/ai-cli-interactive/releases"
# Same key as build/release.pub. scripts/sign-release.sh checks that.
release_key="-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAk5CXThckHOueSkxazuZ9XevgeZOX40iBFTYkiLLh2IQ=
-----END PUBLIC KEY-----"

fail() {
  echo "install.sh: $*" >&2
  exit 1
}

fetch() { curl -fsSL --retry 3 --connect-timeout 15 "$@"; }

# Everything is in a function, so that a partly downloaded script does nothing.
main() {
  local arch tag dir name base expected missing
  [[ "$(uname -s)" == Linux ]] || fail "only Linux is supported"
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "there is no release for $(uname -m)" ;;
  esac
  for tool in curl tar openssl sha256sum; do
    command -v "$tool" >/dev/null || fail "$tool is required"
  done

  tag="${VERSION:-}"
  if [[ -z "$tag" ]]; then
    # The latest release redirects to its tag.
    tag="$(fetch -o /dev/null -w '%{url_effective}' "$releases/latest")" || fail "cannot find the latest release"
    tag="${tag##*/}"
  fi
  tag="v${tag#v}"
  [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || fail "no release found"

  dir="${INSTALL_DIR:-$HOME/.local/bin}"
  mkdir -p "$dir"
  dir="$(cd "$dir" && pwd)"
  [[ -w "$dir" ]] || fail "cannot write to $dir"

  # Not local: the trap runs after main has returned.
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  name="ai-cli-interactive-$tag-linux-$arch.tar.gz"
  base="$releases/download/$tag"
  echo "Downloading ai-cli-interactive $tag for linux-$arch..."
  for file in SHA256SUMS SHA256SUMS.sig "$name"; do
    fetch -o "$tmp/$file" "$base/$file" || fail "cannot download $base/$file"
  done

  printf '%s\n' "$release_key" >"$tmp/release.pub"
  openssl pkeyutl -verify -rawin -pubin -inkey "$tmp/release.pub" \
    -in "$tmp/SHA256SUMS" -sigfile "$tmp/SHA256SUMS.sig" >/dev/null 2>&1 ||
    fail "the signature is not valid, or openssl is older than 3.0. Nothing was installed"
  expected="$(awk -v name="$name" '$2 == name { print $1 }' "$tmp/SHA256SUMS")"
  [[ -n "$expected" && "$(sha256sum <"$tmp/$name")" == "$expected  -" ]] ||
    fail "the checksum of $name does not match. Nothing was installed"

  mkdir "$tmp/new"
  tar -xzf "$tmp/$name" -C "$tmp/new" ai-cli-interactive
  # A rename also works while the old version is running.
  install -m 755 "$tmp/new/ai-cli-interactive" "$dir/.ai-cli-interactive.new"
  mv -f "$dir/.ai-cli-interactive.new" "$dir/ai-cli-interactive"
  echo "Installed $dir/ai-cli-interactive"

  missing="$(ldd "$dir/ai-cli-interactive" 2>/dev/null | awk '/not found/ { print "  " $1 }' || true)"
  if [[ -n "$missing" ]]; then
    printf '\nThese libraries are missing:\n%s\n' "$missing"
    echo "Install GTK 4 and WebKitGTK 6.0. On Debian or Ubuntu: sudo apt install libgtk-4-1 libwebkitgtk-6.0-4"
  fi
  if [[ ":$PATH:" != *":$dir:"* ]]; then
    printf '\n%s is not in your PATH. Add it, or run the app by its full path.\n' "$dir"
  fi
  printf '\nTo let Claude Code control the app, run:\n  claude mcp add -s user ai-cli-interactive -- "%s/ai-cli-interactive" mcp\n' "$dir"
}

main
