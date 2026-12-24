package session

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// shellArgs start a login shell on macOS, like its own terminal does: the setup of a shell is often
// in files that only a login shell reads.
var shellArgs = func() []string {
	if runtime.GOOS == "darwin" {
		return []string{"-l"}
	}
	return nil
}()

// DefaultShell is the shell of the user.
func DefaultShell(env []string) string {
	if runtime.GOOS == "windows" {
		// SHELL is not used: Git Bash sets it to a path that only exists there.
		for _, name := range []string{"pwsh.exe", "powershell.exe"} {
			if path, err := exec.LookPath(name); err == nil {
				return path
			}
		}
		return cmp.Or(os.Getenv("ComSpec"), "cmd.exe")
	}
	shell := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "SHELL="); ok {
			shell = v
		}
	}
	if runtime.GOOS == "darwin" {
		return cmp.Or(shell, "/bin/zsh")
	}
	return cmp.Or(shell, "/bin/sh")
}

// unwrap finds the real program behind a script that npm installs on Windows. Running the script
// itself is not safe: cmd.exe would interpret the arguments again, and garble the JSON in them.
func unwrap(path string, args []string) (string, []string, error) {
	if runtime.GOOS != "windows" {
		return path, args, nil
	}
	if found, err := exec.LookPath(path); err == nil {
		path = found
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != ".cmd" && ext != ".bat" {
		return path, args, nil
	}
	script, err := os.ReadFile(path)
	if err != nil {
		return "", nil, err
	}
	target := shimTarget(string(script), filepath.Dir(path))
	switch strings.ToLower(filepath.Ext(target)) {
	case "":
		return "", nil, fmt.Errorf("Cannot run %s, because it is a script. Choose the .exe file in the settings.", path)
	case ".exe":
		return target, args, nil
	}
	node := filepath.Join(filepath.Dir(path), "node.exe")
	if _, err := os.Stat(node); err != nil {
		if node, err = exec.LookPath("node.exe"); err != nil {
			return "", nil, fmt.Errorf("Cannot run %s, because Node.js was not found: %w", path, err)
		}
	}
	return node, append([]string{target}, args...), nil
}

// shimRE finds the program that gets all arguments of the script, as npm and pnpm write it:
// "%dp0%\node_modules\x\cli.js" %* or "%~dp0\..\x\cli.exe" %*
var shimRE = regexp.MustCompile(`(?i)"%(?:~dp0|dp0%)\\?([^"%]+\.(?:exe|js|cjs|mjs))"[ \t]+%\*`)

// shimTarget returns the program that a script in folder runs, or "" if it is not a known kind.
func shimTarget(script, folder string) string {
	m := shimRE.FindStringSubmatch(script)
	if m == nil {
		return ""
	}
	return filepath.Join(folder, filepath.FromSlash(strings.ReplaceAll(m[1], `\`, "/")))
}
