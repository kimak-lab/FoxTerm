package session

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestShimTarget(t *testing.T) {
	const npm = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\n" +
		"IF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
		"endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n"
	const pnpm = "@SETLOCAL\r\n@IF EXIST \"%~dp0\\node.exe\" (\r\n  \"%~dp0\\node.exe\"  \"%~dp0\\..\\x\\cli.mjs\" %*\r\n) ELSE (\r\n  node  \"%~dp0\\..\\x\\cli.mjs\" %*\r\n)\r\n"
	folder := filepath.Join("programs", "npm")
	for name, c := range map[string]struct{ script, want string }{
		"npm script":  {npm, "programs/npm/node_modules/@openai/codex/bin/codex.js"},
		"npm program": {"@ECHO off\r\n\"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\bin\\claude.exe\"   %*\r\n", "programs/npm/node_modules/@anthropic-ai/claude-code/bin/claude.exe"},
		"pnpm":        {pnpm, "programs/x/cli.mjs"},
		"own script":  {"@echo off\r\nset X=1\r\nclaude.exe --verbose %*\r\n", ""},
		// It adds arguments of its own, which must not get lost.
		"extra arguments": {"\"%~dp0\\claude.exe\" --verbose %*\r\n", ""},
	} {
		if got := shimTarget(c.script, folder); got != filepath.FromSlash(c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestInFolder(t *testing.T) {
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	for _, c := range []struct {
		path, folder string
		want         bool
	}{
		{"shop", "shop", true},
		{"shop/api", "shop", true},
		{"shop 2", "shop", false},
		{"", "shop", false},
		{"shop", "", true},
		{"", "", true},
		{"SHOP/api", "shop", runtime.GOOS == "windows"},
		{"SHOP", "shop", runtime.GOOS == "windows"},
	} {
		path, folder := filepath.Join(root, filepath.FromSlash(c.path)), filepath.Join(root, c.folder)
		if got := inFolder(path, folder); got != c.want {
			t.Errorf("%s in %s: %v", path, folder, got)
		}
	}
}
