#!/usr/bin/env bash
# Checks that the mcp and hook commands of an earlier release work with the app in this folder. MCP
# servers that are already running keep using the old version after an update.
#
#   scripts/compat.sh v1.2.3          download that release and check it
#   scripts/compat.sh path/to/foxterm check a program that is already there
#
# Do not run this in a terminal of FoxTerm: there, the mcp command only offers the tools for the wiki and for messages.
set -euo pipefail
cd "$(dirname "$0")/.."

previous=${1:?usage: scripts/compat.sh <version or program>}
if [[ ! -f "$previous" ]]; then
	exe=
	case "$(uname -s)" in
		Linux) os=linux ;;
		MINGW* | MSYS*) os=windows exe=.exe ;;
		*) echo "There is no release for this system." >&2; exit 1 ;;
	esac
	case "$(uname -m)" in
		x86_64) arch=amd64 ;;
		aarch64 | arm64) arch=arm64 ;;
		*) echo "There is no release for this processor." >&2; exit 1 ;;
	esac
	temp=$(mktemp -d)
	trap 'rm -rf "$temp"' EXIT
	name="foxterm-$1-$os-$arch.tar.gz"
	for file in "$name" SHA256SUMS; do
		curl -fsSL -o "$temp/$file" "https://github.com/kimak-lab/FoxTerm/releases/download/$1/$file"
	done
	(cd "$temp" && sha256sum -c --ignore-missing --quiet SHA256SUMS && tar -xzf "$name")
	previous="$temp/foxterm$exe"
fi
previous=$(realpath "$previous")
if command -v cygpath >/dev/null; then previous=$(cygpath -w "$previous"); fi

FOXTERM_PREVIOUS=$previous go test -count=1 -v -run '^TestPreviousProgram$' ./internal/adapter/mcpserver
