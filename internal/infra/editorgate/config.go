package editorgate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"foxterm/internal/domain/editor"
)

// SSHConfig writes the settings of ssh with which editors find the computers. They are in a file of FoxTerm, and the
// file of the user only gets one line that includes it.
type SSHConfig struct {
	// Folder is where FoxTerm keeps its file, and User the file of the user, which is ~/.ssh/config.
	Folder, User string
	// Program is FoxTerm, and Socket is where it finds the app.
	Program, Socket string
}

func (c SSHConfig) config() string { return filepath.Join(c.Folder, "config") }
func (c SSHConfig) known() string  { return filepath.Join(c.Folder, "known_hosts") }

// include is the line in the file of the user.
func (c SSHConfig) include() string { return "Include " + quote(filepath.ToSlash(c.config())) }

func quote(path string) string { return `"` + path + `"` }

// Set makes the computers known to ssh, by the names of editor.Alias. hostKey is a line of known_hosts without the
// name. Without computers, everything of FoxTerm is removed.
func (c SSHConfig) Set(computers []string, hostKey string) error {
	if len(computers) == 0 {
		err := c.exclude()
		return errors.Join(err, remove(c.config()), remove(c.known()), remove(c.Folder))
	}
	for _, path := range []string{c.Folder, c.Program, c.Socket} {
		if strings.ContainsAny(path, "\"'\n\r") {
			return fmt.Errorf("ssh cannot use the path %q.", path)
		}
	}
	var config, known strings.Builder
	config.WriteString("# FoxTerm writes this file, so that editors can open projects of other computers.\n")
	for _, computer := range computers {
		alias := editor.Alias(computer)
		fmt.Fprintf(&config, "\nHost %s\n", alias)
		for _, line := range []string{
			"HostName " + alias, "User foxterm", "Port 22", "HostKeyAlias " + alias,
			"UserKnownHostsFile " + quote(filepath.ToSlash(strings.ReplaceAll(c.known(), "%", "%%"))), "StrictHostKeyChecking yes", "UpdateHostKeys no",
			// Nobody logs in here: FoxTerm looks at which program connects.
			"PreferredAuthentications none", "IdentityFile none", "IdentitiesOnly yes", "ForwardAgent no", "ForwardX11 no",
			// A connection that is kept open could be used by other programs.
			"ControlMaster no", "ControlPath none", "ControlPersist no",
			"ProxyCommand " + c.proxy(computer),
		} {
			config.WriteString("  " + line + "\n")
		}
		fmt.Fprintf(&known, "%s %s\n", alias, hostKey)
	}
	if err := os.MkdirAll(c.Folder, 0o700); err != nil {
		return err
	}
	if err := replace(c.known(), []byte(known.String()), 0o600); err != nil {
		return err
	}
	if err := replace(c.config(), []byte(config.String()), 0o600); err != nil {
		return err
	}
	return c.addInclude()
}

// proxy is a line for the shell, before which ssh puts exec. ssh gives % a meaning.
func (c SSHConfig) proxy(computer string) string {
	program, socket := strings.ReplaceAll(c.Program, "%", "%%"), strings.ReplaceAll(c.Socket, "%", "%%")
	if runtime.GOOS == "windows" {
		return quote(program) + " " + ProxyCommand + " " + quote(socket) + " " + computer
	}
	return "'" + program + "' " + ProxyCommand + " '" + socket + "' " + computer
}

// addInclude puts the line first, because ssh takes the first value of a setting, and because it would belong to a
// Host after one.
func (c SSHConfig) addInclude() error {
	body, err := os.ReadFile(c.User)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if slices.Contains(strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n"), c.include()) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.User), 0o700); err != nil {
		return err
	}
	return c.writeUser(c.include() + "\n" + string(body))
}

// exclude takes the line away again, and nothing else.
func (c SSHConfig) exclude() error {
	body, err := os.ReadFile(c.User)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var kept strings.Builder
	for line := range strings.SplitAfterSeq(string(body), "\n") {
		if strings.TrimRight(line, "\r\n") != c.include() {
			kept.WriteString(line)
		}
	}
	switch {
	case kept.Len() == len(body):
		return nil
	case kept.Len() == 0:
		return os.Remove(c.User) // it was made for the line
	}
	return c.writeUser(kept.String())
}

// writeUser keeps the permissions, and a link to a file that is somewhere else.
func (c SSHConfig) writeUser(body string) error {
	path, mode := c.User, fs.FileMode(0o600)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return replace(path, []byte(body), mode)
}

// replace writes a file so that ssh never sees half of it.
func replace(path string, body []byte, mode fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".foxterm-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // this fails after the rename
	_, err = f.Write(body)
	if runtime.GOOS != "windows" { // where this only knows about read-only files
		err = errors.Join(err, f.Chmod(mode))
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
