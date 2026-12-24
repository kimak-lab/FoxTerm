#!/usr/bin/env bash
# Installs or updates foxterm from GitHub Releases, for the current user only.
#
#   curl -fsSL https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.sh | bash
#
# Options, as environment variables:
#   VERSION      release to install, such as v1.2.3 (default: the latest)
#   INSTALL_DIR  where to put the app (default: ~/.local/bin, or ~/Applications on macOS)
set -euo pipefail

releases="https://github.com/kimak-lab/FoxTerm/releases"
# Same key as build/release.pub. scripts/sign-release.sh checks that.
release_key="-----BEGIN PUBLIC KEY-----
MCowBQYDK2VwAyEAk5CXThckHOueSkxazuZ9XevgeZOX40iBFTYkiLLh2IQ=
-----END PUBLIC KEY-----"
# The same key for ssh-keygen, because the openssl of macOS cannot check the signature.
release_key_ssh="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJOQl04XJBzrnkpMWs7mfV3r4HmTl+NIgRU2JIiy4diE"

fail() {
  echo "install.sh: $*" >&2
  exit 1
}

fetch() { curl -fsSL --retry 3 --connect-timeout 15 "$@"; }

sha256() {
  if [[ "$os" == darwin ]]; then shasum -a 256; else sha256sum; fi
}

# Checks that SHA256SUMS is signed with the release key.
verify_sums() {
  if [[ "$os" == darwin ]]; then
    printf 'foxterm %s\n' "$release_key_ssh" >"$tmp/signers"
    ssh-keygen -Y verify -f "$tmp/signers" -I foxterm -n foxterm \
      -s "$tmp/$signature" <"$tmp/SHA256SUMS" >/dev/null 2>&1 ||
      fail "the signature is not valid. Nothing was installed"
  else
    printf '%s\n' "$release_key" >"$tmp/release.pub"
    openssl pkeyutl -verify -rawin -pubin -inkey "$tmp/release.pub" \
      -in "$tmp/SHA256SUMS" -sigfile "$tmp/$signature" >/dev/null 2>&1 ||
      fail "the signature is not valid, or openssl is older than 3.0. Nothing was installed"
  fi
}

# Checks a downloaded file against the signed SHA256SUMS.
verify() {
  local expected
  expected="$(awk -v name="$1" '$2 == name { print $1 }' "$tmp/SHA256SUMS")"
  [[ -n "$expected" && "$(sha256 <"$tmp/$1")" == "$expected  -" ]] ||
    fail "the checksum of $1 does not match. Nothing was installed"
}

# Adds the app and its icon to the application menu.
add_to_menu() {
  local bin="$1" icon="$2" data="${XDG_DATA_HOME:-$HOME/.local/share}" command
  # Escaped as the desktop entry specification requires.
  command="$(printf '%s' "$bin" | sed -e 's/["`$\\]/\\&/g' -e 's/\\/\\\\/g' -e 's/%/%%/g')"
  # StartupWMClass must equal appID in app.go, so that the window gets this icon.
  install -D -m 644 "$icon" "$data/icons/hicolor/scalable/apps/foxterm.svg" &&
    mkdir -p "$data/applications" &&
    cat >"$data/applications/foxterm.desktop" <<EOF &&
[Desktop Entry]
Type=Application
Name=FoxTerm
Comment=Control your AI CLIs from one window
Exec="$command"
Icon=foxterm
Terminal=false
Categories=Development;
StartupWMClass=io.github.kimak_lab.foxterm
EOF
    # Makes the desktop notice the new icon, even if it has an icon cache.
    touch "$data/icons/hicolor"
}

# Puts the unpacked program in $dir. It sets exe to its path.
install_linux() {
  local missing
  exe="$dir/foxterm"
  # A rename also works while the old version is running.
  install -m 755 "$tmp/new/foxterm" "$dir/.foxterm.new"
  mv -f "$dir/.foxterm.new" "$exe"
  echo "Installed $exe"
  add_to_menu "$exe" "$tmp/$icon" ||
    echo "Could not add the app to the application menu. You can still run it from a terminal."

  missing="$(ldd "$exe" 2>/dev/null | awk '/not found/ { print "  " $1 }' || true)"
  if [[ -n "$missing" ]]; then
    printf '\nThese libraries are missing:\n%s\n' "$missing"
    echo "Install GTK 4 and WebKitGTK 6.0. On Debian or Ubuntu: sudo apt install libgtk-4-1 libwebkitgtk-6.0-4"
  fi
  if [[ ":$PATH:" != *":$dir:"* ]]; then
    printf '\n%s is not in your PATH. Add it, or run the app by its full path.\n' "$dir"
  fi
}

# Like install_linux, for an app bundle.
install_darwin() {
  local app="$dir/FoxTerm.app"
  exe="$app/Contents/MacOS/foxterm"
  [[ -x "$tmp/new/FoxTerm.app/Contents/MacOS/foxterm" ]] || fail "the archive has no app. Nothing was installed"
  # Copied next to the old version first, so that a full disk does not leave half an app.
  rm -rf "$dir/.FoxTerm.new.app" "$dir/.FoxTerm.old.app"
  cp -R "$tmp/new/FoxTerm.app" "$dir/.FoxTerm.new.app"
  if [[ -e "$app" ]]; then mv "$app" "$dir/.FoxTerm.old.app"; fi
  mv "$dir/.FoxTerm.new.app" "$app"
  rm -rf "$dir/.FoxTerm.old.app"
  echo "Installed $app"
  echo "Open it from the Finder or Spotlight, or run: open \"$app\""
}

# Everything is in a function, so that a partly downloaded script does nothing.
main() {
  local arch tag dir name icon base exe tools files
  case "$(uname -s)" in
    Linux)
      os=linux signature=SHA256SUMS.sig tools="curl tar openssl sha256sum"
      dir="${INSTALL_DIR:-$HOME/.local/bin}"
      ;;
    Darwin)
      os=darwin signature=SHA256SUMS.sshsig tools="curl tar ssh-keygen shasum"
      dir="${INSTALL_DIR:-$HOME/Applications}"
      ;;
    *) fail "only Linux and macOS are supported here. On Windows, use install.ps1" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "there is no release for $(uname -m)" ;;
  esac
  if [[ "$os" == darwin ]]; then
    # A terminal that runs under Rosetta says that the Mac has an Intel processor.
    if [[ "$(sysctl -n hw.optional.arm64 2>/dev/null)" == 1 ]]; then arch=arm64; fi
    [[ "$(sw_vers -productVersion | cut -d. -f1)" -ge 13 ]] || fail "macOS 13 or newer is required"
  fi
  for tool in $tools; do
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

  mkdir -p "$dir"
  dir="$(cd "$dir" && pwd)"
  [[ -w "$dir" ]] || fail "cannot write to $dir"

  # Not local: the trap runs after main has returned.
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  name="foxterm-$tag-$os-$arch.tar.gz"
  icon="foxterm-$tag.svg"
  files="$name"
  if [[ "$os" == linux ]]; then files="$name $icon"; fi
  base="$releases/download/$tag"
  echo "Downloading foxterm $tag for $os-$arch..."
  for file in SHA256SUMS "$signature" $files; do
    fetch -o "$tmp/$file" "$base/$file" || fail "cannot download $base/$file"
  done

  verify_sums
  for file in $files; do verify "$file"; done

  mkdir "$tmp/new"
  tar -xzf "$tmp/$name" -C "$tmp/new"
  "install_$os"
  printf '\nTo let Claude Code control the app, run:\n  claude mcp add -s user foxterm -- "%s" mcp\n' "$exe"
}

main
