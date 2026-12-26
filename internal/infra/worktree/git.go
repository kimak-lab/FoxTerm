package worktree

// Git runs programs that a repository names: hooks, filters, core.fsmonitor, and transports. A
// repository that the user has opened can name anything there, so FoxTerm runs none of it. Every git
// command of this package goes through Store.git, which turns all of that off.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	errNoGit  = errors.New("Git is not installed.")
	errOldGit = errors.New("Git 2.31 or newer is needed for worktrees.")
)

const (
	// Older versions ignore GIT_CONFIG_COUNT, so hooks and filters would run.
	minMajor, minMinor = 2, 31
	// A checkout of a large repository takes long, but nothing may hang forever.
	gitTimeout = 10 * time.Minute
	// Longer output is not read, and counts as a failure: nothing is removed after half a list.
	maxOutput = 64 << 20
)

// hookEvents are the hooks that the commands of this package would run.
var hookEvents = []string{"post-checkout", "reference-transaction", "post-index-change"}

// place is where a git command runs: in a repository, or in a worktree with its own git folder.
type place struct {
	dir string
	// gitDir and workTree are set for a worktree. They are given to git so that neither its .git file nor
	// core.worktree can lead a command to another folder.
	gitDir, workTree string
}

func repository(dir string) place { return place{dir: dir} }

var versionRE = regexp.MustCompile(`^git version (\d+)\.(\d+)`)

// program returns the path of git. It is looked up once, and again as long as it was not found.
// s.finding must not be held.
func (s *Store) program(ctx context.Context) (string, error) {
	s.finding.Lock()
	defer s.finding.Unlock()
	if s.gitPath != "" {
		return s.gitPath, nil
	}
	name := s.cfg.Git
	if name == "" {
		name = "git"
	}
	// LookPath refuses a program in the current folder, which on Windows could be one of a repository.
	path, err := exec.LookPath(name)
	if err != nil {
		return "", errNoGit
	}
	// Without the command line tools, /usr/bin/git of macOS only opens a dialog that offers them.
	if runtime.GOOS == "darwin" && path == "/usr/bin/git" && exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Run() != nil {
		return "", errNoGit
	}
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = s.environment(nil, place{})
	out, err := cmd.Output()
	if err != nil {
		return "", errNoGit
	}
	v := versionRE.FindSubmatch(out)
	if v == nil {
		return "", errOldGit
	}
	major, _ := strconv.Atoi(string(v[1]))
	minor, _ := strconv.Atoi(string(v[2]))
	if major < minMajor || major == minMajor && minor < minMinor {
		return "", errOldGit
	}
	s.gitPath = path
	return path, nil
}

// environment is the one of every git command: nothing of GIT_* is inherited, no transport may be
// used, and config has the settings that override those of the repository.
func (s *Store) environment(config [][2]string, at place) []string {
	env := slices.DeleteFunc(slices.Clone(s.cfg.Env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		return strings.HasPrefix(name, "GIT_") || name == "LC_ALL"
	})
	env = append(env,
		"LC_ALL=C",
		// Empty allows no protocol at all. protocol.allow of a repository cannot change it, and a
		// partial clone can name a transport that runs a program.
		"GIT_ALLOW_PROTOCOL=",
		"GIT_NO_LAZY_FETCH=1",
		// git-lfs reads the config of the repository, which can name programs.
		"GIT_LFS_SKIP_SMUDGE=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(config)),
	)
	for i, kv := range config {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}
	if at.gitDir != "" {
		env = append(env, "GIT_DIR="+at.gitDir, "GIT_WORK_TREE="+at.workTree)
	}
	if runtime.GOOS == "windows" {
		env = append(env, "NoDefaultCurrentDirectoryInExePath=1")
	}
	return env
}

// fixedConfig is what overrides the repository whatever it says.
func (s *Store) fixedConfig() [][2]string {
	config := [][2]string{
		{"core.hooksPath", s.noHooks()},
		{"core.fsmonitor", "false"},
		{"core.ignoreStat", "false"},
		{"submodule.recurse", "false"},
		{"status.submoduleSummary", "false"},
		{"log.showSignature", "false"},
		{"worktree.useRelativePaths", "false"},
		{"gc.auto", "0"},
		{"maintenance.auto", "false"},
	}
	// Hooks can also come from config, since Git 2.54. core.hooksPath does not turn those off.
	for _, event := range hookEvents {
		config = append(config, [2]string{"hook." + event + ".enabled", "false"})
	}
	if runtime.GOOS == "windows" {
		config = append(config, [2]string{"core.longpaths", "true"})
	}
	return config
}

// overrides reads the config that counts at a place, and returns the settings that keep every program
// of the repository from running there.
func (s *Store) overrides(ctx context.Context, at place) ([][2]string, error) {
	fixed := s.fixedConfig()
	// Reading config runs nothing.
	out, err := s.exec(ctx, at, fixed, "config", "--list", "--show-scope", "--includes", "-z")
	if err != nil {
		return nil, err
	}
	// The filters of the repository, with the programs that it names for them.
	filters := map[string][]string{}
	// The programs of filters that the user has set up, such as git lfs install does.
	own := map[string]string{}
	var hooks []string
	parts := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(parts); i += 2 {
		scope := parts[i]
		key, value, _ := strings.Cut(parts[i+1], "\n")
		section, rest, _ := strings.Cut(key, ".")
		dot := strings.LastIndexByte(rest, '.')
		if dot < 0 || scope == "command" {
			continue
		}
		name, variable := rest[:dot], rest[dot+1:]
		ofRepository := scope != "global" && scope != "system"
		switch section {
		case "filter":
			if ofRepository {
				if !slices.Contains(filters[name], variable) {
					filters[name] = append(filters[name], variable)
				}
			} else {
				own[name+"."+variable] = value
			}
		case "hook":
			// Also the user's own: FoxTerm runs no hooks.
			if !slices.Contains(hooks, name) {
				hooks = append(hooks, name)
			}
		}
	}
	for name, variables := range filters {
		// Only what the repository sets is replaced, by the user's own or by nothing. An empty process
		// that the repository does not set would also turn off the user's smudge and clean.
		for _, variable := range variables {
			if variable == "smudge" || variable == "clean" || variable == "process" {
				fixed = append(fixed, [2]string{"filter." + name + "." + variable, own[name+"."+variable]})
			}
		}
		fixed = append(fixed, [2]string{"filter." + name + ".required", "false"})
	}
	for _, name := range hooks {
		fixed = append(fixed, [2]string{"hook." + name + ".enabled", "false"}, [2]string{"hook." + name + ".event", ""})
	}
	return fixed, nil
}

// git runs a git command at a place, without any hook or program of the repository, and returns what it
// prints.
func (s *Store) git(ctx context.Context, at place, args ...string) ([]byte, error) {
	config, err := s.overrides(ctx, at)
	if err != nil {
		return nil, err
	}
	return s.exec(ctx, at, config, args...)
}

// line is git for one line of output.
func (s *Store) line(ctx context.Context, at place, args ...string) (string, error) {
	out, err := s.git(ctx, at, args...)
	return strings.TrimRight(string(out), "\r\n"), err
}

// gitError is a command that git has run and that failed.
type gitError struct {
	code    int
	message string
}

func (e *gitError) Error() string { return e.message }

// notFound reports whether git ran and answered no, as rev-parse --verify -q does.
func notFound(err error) bool {
	e, ok := errors.AsType[*gitError](err)
	return ok && e.code == 1
}

type limited struct {
	bytes.Buffer
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	if l.Len()+len(p) > maxOutput {
		l.over = true
		return len(p), nil
	}
	return l.Buffer.Write(p)
}

func (s *Store) exec(ctx context.Context, at place, config [][2]string, args ...string) ([]byte, error) {
	path, err := s.program(ctx)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.noHooks(), 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = at.dir
	cmd.Env = s.environment(config, at)
	cmd.WaitDelay = time.Second
	var out, problem limited
	cmd.Stdout, cmd.Stderr = &out, &problem
	err = cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		message := strings.TrimSpace(problem.String())
		if message == "" {
			message = fmt.Sprintf("git %s failed (%v).", args[0], err)
		}
		return nil, &gitError{exit.ExitCode(), message}
	}
	if err != nil {
		return nil, fmt.Errorf("Cannot run git: %w", err)
	}
	if out.over {
		return nil, fmt.Errorf("The output of git %s is too large to read.", args[0])
	}
	return out.Bytes(), nil
}

// noHooks is an empty folder of FoxTerm that core.hooksPath is set to.
func (s *Store) noHooks() string { return filepath.Join(filepath.Dir(s.cfg.Folder), "no-hooks") }
