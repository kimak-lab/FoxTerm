package editor

import (
	"errors"
	"path"
	"slices"
	"strings"
	"time"
)

// Program is a running program, as the system describes it.
type Program struct {
	PID int
	// Path is the whole path of the program, with "/" between its parts, or "" if it is not known.
	Path string
	// Started tells it apart from a later program with the same PID.
	Started time.Time
	// Terminal means that it belongs to a terminal.
	Terminal bool
	// Agent means that it is a session of an AI CLI.
	Agent bool
}

// Name is the program without its folder.
func (p Program) Name() string {
	if p.Path == "" {
		return "unknown"
	}
	return path.Base(p.Path)
}

// Origin is the editor that a connection comes from.
type Origin struct {
	Editor ID
	// PID and Started are those of the program of the editor that the others belong to.
	PID     int
	Started time.Time
}

// The reasons why a connection does not come from an editor that the user has opened.
var (
	ErrFromAgent    = errors.New("it comes from an AI session")
	ErrFromTerminal = errors.New("it comes from a terminal")
	ErrNotEditor    = errors.New("it does not come from an editor")
)

// between are the programs that can be between FoxTerm and an editor: ssh, what runs it to copy files, and the shells
// that all of them start others with.
var between = []string{"ssh", "ssh.exe", "sftp", "sftp.exe", "scp", "scp.exe", "sh", "dash", "bash", "zsh", "cmd.exe"}

// FindOrigin finds the editor that a connection comes from. chain has the program that has connected, which must be self,
// then its parent, and so on. roots has the folders, or the programs, of each editor, see Root.
//
// A program that runs as the same user can still pretend to be an editor. So this alone does not let anyone in.
func FindOrigin(chain []Program, self string, roots map[ID][]string) (Origin, error) {
	if len(chain) == 0 || !same(chain[0].Path, self) {
		return Origin{}, ErrNotEditor
	}
	// In any of them: an agent can start an editor too.
	if slices.ContainsFunc(chain, func(p Program) bool { return p.Agent }) {
		return Origin{}, ErrFromAgent
	}
	var out Origin
	for i, p := range chain {
		id := of(p.Path, roots)
		if out.Editor != "" {
			// The first program of the editor, which the others belong to.
			if id != out.Editor {
				break
			}
			out.PID, out.Started = p.PID, p.Started
			continue
		}
		switch {
		case id != "":
			out = Origin{Editor: id, PID: p.PID, Started: p.Started}
		case p.Terminal:
			// Also the terminal inside of an editor, where agents can run.
			return Origin{}, ErrFromTerminal
		case i > 0 && !slices.ContainsFunc(between, func(name string) bool { return strings.EqualFold(name, p.Name()) }):
			return Origin{}, ErrNotEditor
		}
	}
	if out.Editor == "" {
		return out, ErrNotEditor
	}
	return out, nil
}

func same(a, b string) bool { return a != "" && strings.EqualFold(a, b) }

// of returns the editor that a program belongs to, or "".
func of(program string, roots map[ID][]string) ID {
	for _, id := range All {
		for _, root := range roots[id] {
			if same(program, root) || root != "" && len(program) > len(root) && program[len(root)] == '/' && strings.EqualFold(program[:len(root)], root) {
				return id
			}
		}
	}
	return ""
}

// shared are folders that have many programs.
var shared = []string{"/", "/usr", "/usr/local", "/opt", "/bin", "/usr/bin", "/usr/local/bin", "/snap/bin", "/sbin", "/usr/sbin"}

// Root returns the folder that an editor is installed in, for the real path of its program with "/" between its parts.
// If that folder has other programs too, it is the program itself.
func Root(program string) string {
	if app := strings.Index(program, ".app/"); app >= 0 && strings.HasPrefix(program, "/Applications/") {
		return program[:app+len(".app")]
	}
	folder := path.Dir(program)
	if path.Base(folder) == "bin" {
		folder = path.Dir(folder)
	}
	// ~/.local is for all programs of the user, and so is a home folder.
	if slices.Contains(shared, folder) || strings.HasSuffix(folder, "/.local") || strings.Count(folder, "/") < 2 {
		return program
	}
	return folder
}
