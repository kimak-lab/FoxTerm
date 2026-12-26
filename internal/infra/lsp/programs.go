package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/realpath"
)

// finder looks for the programs of the language servers. It never runs one.
//
// Agents can write in the folders of the projects, so a program in the folder of the project is not
// taken, wherever it was found, and PATH also gets none from another project.
type finder struct {
	env     []string
	project string
	// dirs are the folders of PATH that programs may come from.
	dirs []string
}

// newFinder looks with the environment of the app, for a project in a folder. others are the folders
// of the other local projects. ShellEnv adds ~/.local/bin, as for terminals.
func newFinder(env []string, project string, others []string) finder {
	f := finder{env: procenv.ShellEnv(env), project: project}
	projects := append([]string{project}, others...)
	for _, dir := range filepath.SplitList(f.lookup("PATH")) {
		// A relative folder depends on the working folder, which is the project.
		if filepath.IsAbs(dir) && !inAny(dir, projects) {
			f.dirs = append(f.dirs, dir)
		}
	}
	return f
}

func (f finder) find(l lsp.LanguageServer) (lsp.Program, string) {
	if l.ID == lsp.Go {
		return f.gopls()
	}
	return f.typescript()
}

func (f finder) lookup(name string) string {
	for i := len(f.env) - 1; i >= 0; i-- {
		n, v, ok := strings.Cut(f.env[i], "=")
		if ok && sameName(n, name) {
			return v
		}
	}
	return ""
}

func sameName(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// program returns the program with a name in a folder, or "" if there is none that may run.
func (f finder) program(dir, name string) string {
	if !filepath.IsAbs(dir) {
		return ""
	}
	var names []string
	if runtime.GOOS == "windows" {
		// Not a script, which cmd.exe would run with the project as its working folder.
		names = []string{name + ".exe"}
	} else {
		names = []string{name}
	}
	for _, n := range names {
		if p, err := exec.LookPath(filepath.Join(dir, n)); err == nil && !inAny(p, []string{f.project}) {
			return p
		}
	}
	return ""
}

func (f finder) first(dirs []string, name string) string {
	for _, dir := range dirs {
		if p := f.program(dir, name); p != "" {
			return p
		}
	}
	return ""
}

func (f finder) gopls() (lsp.Program, string) {
	goCommand := f.first(slices.Concat(f.dirs, goFolders(f)), "go")
	gopls := f.first(f.dirs, "gopls")
	if gopls == "" {
		// Where "go install" puts it, which the PATH of a desktop app often lacks.
		var dirs []string
		if bin := f.goEnv("GOBIN"); bin != "" {
			dirs = append(dirs, bin)
		}
		paths := f.goEnv("GOPATH")
		if paths == "" {
			if home := f.home(); home != "" {
				paths = filepath.Join(home, "go")
			}
		}
		for _, p := range filepath.SplitList(paths) {
			if filepath.IsAbs(p) {
				dirs = append(dirs, filepath.Join(p, "bin"))
			}
		}
		gopls = f.first(dirs, "gopls")
	}
	switch {
	case gopls == "":
		return lsp.Program{Language: lsp.Go}, "gopls was not found outside of the project. Install it with: go install golang.org/x/tools/gopls@latest"
	case goCommand == "":
		return lsp.Program{Language: lsp.Go}, "gopls needs the go command, which was not found outside of the project."
	}
	return lsp.Program{Language: lsp.Go, Path: gopls, GoPath: goCommand}, ""
}

func goFolders(f finder) []string {
	var dirs []string
	if root := f.lookup("GOROOT"); root != "" {
		dirs = append(dirs, filepath.Join(root, "bin"))
	}
	switch runtime.GOOS {
	case "windows":
		if files := f.lookup("ProgramFiles"); files != "" {
			dirs = append(dirs, filepath.Join(files, "Go", "bin"))
		}
	case "darwin":
		dirs = append(dirs, "/usr/local/go/bin", "/opt/homebrew/bin", "/usr/local/bin")
	default:
		dirs = append(dirs, "/usr/local/go/bin", "/usr/local/bin")
	}
	return dirs
}

func (f finder) home() string {
	name := "HOME"
	if runtime.GOOS == "windows" {
		name = "USERPROFILE"
	}
	if home := f.lookup(name); filepath.IsAbs(home) {
		return home
	}
	return ""
}

// goEnv returns a setting of Go, from the environment or the file that "go env -w" writes. It does not
// run the go command.
func (f finder) goEnv(name string) string {
	if v := f.lookup(name); v != "" {
		return v
	}
	file := f.lookup("GOENV")
	if file == "off" {
		return ""
	}
	if file == "" {
		var config string
		switch home := f.home(); {
		case runtime.GOOS == "windows":
			config = f.lookup("AppData")
		case runtime.GOOS == "darwin" && home != "":
			config = filepath.Join(home, "Library", "Application Support")
		case f.lookup("XDG_CONFIG_HOME") != "":
			config = f.lookup("XDG_CONFIG_HOME")
		case home != "":
			config = filepath.Join(home, ".config")
		}
		if config == "" {
			return ""
		}
		file = filepath.Join(config, "go", "env")
	}
	r, err := openRegular(file)
	if err != nil {
		return ""
	}
	defer r.Close()
	for lines := bufio.NewScanner(io.LimitReader(r, 1<<20)); lines.Scan(); {
		if v, ok := strings.CutPrefix(lines.Text(), name+"="); ok {
			return v
		}
	}
	return ""
}

// openRegular opens a regular file. A pipe would keep the caller waiting.
func openRegular(name string) (*os.File, error) {
	if info, err := os.Stat(name); err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return os.Open(name)
}

type npmPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func readPackage(dir string) (npmPackage, bool) {
	var p npmPackage
	r, err := openRegular(filepath.Join(dir, "package.json"))
	if err != nil {
		return p, false
	}
	defer r.Close()
	return p, json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&p) == nil
}

// minTypeScript is the first version that has its language server in tsc.
const minTypeScript = 7

var versionRE = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,64}$`)

// newEnough reports whether a package is a TypeScript with a language server.
func newEnough(p npmPackage) bool {
	major, _, _ := strings.Cut(p.Version, ".")
	n, err := strconv.Atoi(major)
	return err == nil && n >= minTypeScript
}

// typescript finds the native program of TypeScript 7 behind a "tsc" on PATH. It is run without the
// script and Node.js in between, and only found where npm and pnpm put it.
func (f finder) typescript() (lsp.Program, string) {
	problem := "TypeScript was not found outside of the project. Install it with: npm install -g typescript"
	for _, dir := range f.dirs {
		var tsc string
		if runtime.GOOS == "windows" {
			for _, n := range []string{"tsc.exe", "tsc.cmd"} {
				if p := filepath.Join(dir, n); isFile(p) {
					tsc = p
					break
				}
			}
		} else {
			tsc = f.program(dir, "tsc")
		}
		if tsc == "" || inAny(tsc, []string{f.project}) {
			continue
		}
		native, why := f.native(tsc)
		if native != "" {
			return lsp.Program{Language: lsp.TypeScript, Path: native}, ""
		}
		if why != "" {
			problem = why
		}
	}
	return lsp.Program{Language: lsp.TypeScript}, problem
}

func isFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// native returns the native program that a "tsc" stands for, or why there is none.
func (f finder) native(tsc string) (string, string) {
	real, err := realpath.Resolve(tsc)
	if err != nil {
		return "", ""
	}
	exe := "tsc"
	if runtime.GOOS == "windows" {
		exe = "tsc.exe"
	}
	var pkg string // the folder of the typescript package
	switch {
	case runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(real), ".cmd"):
		// The script that npm writes next to the global node_modules.
		pkg = filepath.Join(filepath.Dir(real), "node_modules", "typescript")
	case filepath.Base(filepath.Dir(real)) == "bin":
		pkg = filepath.Dir(filepath.Dir(real))
	case filepath.Base(real) == exe && filepath.Base(filepath.Dir(real)) == "lib":
		// Already the native program.
		if p, ok := readPackage(filepath.Dir(filepath.Dir(real))); ok && strings.HasPrefix(p.Name, "@typescript/typescript-") && newEnough(p) {
			return real, ""
		}
	}
	unknown := fmt.Sprintf("%s is not a TypeScript installation that FoxTerm knows. Install it with: npm install -g typescript", tsc)
	p, ok := readPackage(pkg)
	if pkg == "" || !ok || p.Name != "typescript" || !versionRE.MatchString(p.Version) {
		return "", unknown
	}
	if !newEnough(p) {
		return "", fmt.Sprintf("TypeScript %d or newer is needed, and %s is version %s. Install it with: npm install -g typescript", minTypeScript, tsc, p.Version)
	}
	arch := map[string]string{"amd64": "x64", "386": "ia32"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	system := runtime.GOOS
	if system == "windows" {
		system = "win32"
	}
	name := "typescript-" + system + "-" + arch
	// In the node_modules of the package, or next to the package.
	for _, dir := range []string{
		filepath.Join(pkg, "node_modules", "@typescript", name),
		filepath.Join(filepath.Dir(pkg), "@typescript", name),
	} {
		p, ok := readPackage(dir)
		if !ok || p.Name != "@typescript/"+name || !newEnough(p) {
			continue
		}
		if found := f.program(filepath.Join(dir, "lib"), "tsc"); found != "" {
			return found, ""
		}
	}
	return "", unknown
}

// inAny reports whether a path is one of the folders, or in one. It looks at every place that the
// path leads through: a link in a folder of a project decides what runs, also if it points back out.
// It compares the folders themselves, which can be spelled in more than one way.
func inAny(path string, folders []string) bool {
	var infos []os.FileInfo
	for _, folder := range folders {
		if folder == "" {
			continue
		}
		if info, err := os.Stat(folder); err == nil {
			infos = append(infos, info)
		}
	}
	is := func(p string) bool {
		info, err := os.Stat(p)
		return err == nil && slices.ContainsFunc(infos, func(f os.FileInfo) bool { return os.SameFile(f, info) })
	}
	places, ok := placesOf(path)
	// A chain of links that does not end cannot be judged.
	if !ok || slices.ContainsFunc(places, is) {
		return true
	}
	// Windows also has links that are followed differently, such as junctions.
	if real, err := realpath.Resolve(path); err == nil {
		for p := real; ; p = filepath.Dir(p) {
			if is(p) {
				return true
			}
			if filepath.Dir(p) == p {
				break
			}
		}
	}
	return false
}

// placesOf returns every file and folder that opening a path goes through, following one link at a
// time. ok is false if there are too many links.
func placesOf(path string) (places []string, ok bool) {
	const separator = string(filepath.Separator)
	split := func(p string) (string, []string) {
		volume := filepath.VolumeName(p)
		return volume + separator, strings.Split(p[len(volume):], separator)
	}
	current, rest := split(filepath.Clean(path))
	places = []string{current}
	for links := 0; len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..": // only from the target of a link
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, part)
		places = append(places, next)
		target, err := os.Readlink(next)
		if err != nil {
			current = next
			continue
		}
		if links++; links > 40 {
			return nil, false
		}
		target = filepath.FromSlash(target)
		switch {
		case filepath.IsAbs(target):
			root, parts := split(target)
			current, rest = root, append(parts, rest...)
			places = append(places, current)
		case strings.HasPrefix(target, separator): // on Windows, from the root of the same drive
			current = filepath.VolumeName(next) + separator
			rest = append(strings.Split(target, separator), rest...)
		default:
			rest = append(strings.Split(target, separator), rest...)
		}
	}
	return places, true
}
