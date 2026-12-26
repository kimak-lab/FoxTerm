package files

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/files"
)

// write creates a file in dir, with the folders that it needs.
func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// link creates a symlink in dir. Windows only allows that with developer mode or as administrator.
func link(t *testing.T, dir, name, target string) {
	t.Helper()
	if err := os.Symlink(filepath.FromSlash(target), filepath.Join(dir, filepath.FromSlash(name))); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symlinks: %v", err)
		}
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string, reveal bool) files.File {
	t.Helper()
	f, err := Read(dir, name, reveal)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f
}

func names(entries []files.Entry) []string {
	out := []string{}
	for _, e := range entries {
		if e.Dir {
			e.Name += "/"
		}
		out = append(out, e.Name)
	}
	return out
}

func TestListAndRead(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "src/cart.ts", "export const total = 0\n")
	write(t, dir, "Zeta.txt", "")
	write(t, dir, "alpha.txt", "a")
	write(t, dir, "test/a.txt", "a")

	for _, name := range []string{"", "."} {
		l, err := List(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := names(l.Entries), []string{"src/", "test/", "alpha.txt", "Zeta.txt"}; !slices.Equal(got, want) || l.Truncated {
			t.Errorf("%q: %q %v", name, got, l.Truncated)
		}
	}
	l, err := List(dir, "src")
	if err != nil || !slices.Equal(names(l.Entries), []string{"cart.ts"}) {
		t.Errorf("src: %q %v", names(l.Entries), err)
	}

	if f := read(t, dir, "src/cart.ts", false); f != (files.File{Text: "export const total = 0\n", Size: 23}) {
		t.Errorf("%+v", f)
	}
	if f := read(t, dir, "Zeta.txt", false); f != (files.File{}) {
		t.Errorf("empty file: %+v", f)
	}

	if _, err := Read(dir, "src", false); !errors.Is(err, files.ErrNotFile) {
		t.Errorf("reading a folder: %v", err)
	}
	if _, err := Read(dir, "", false); err == nil {
		t.Error("read a file without a name")
	}
	if _, err := List(dir, "alpha.txt"); !errors.Is(err, files.ErrNotFolder) {
		t.Errorf("listing a file: %v", err)
	}
	if _, err := Read(dir, "gone.txt", false); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := List(filepath.Join(dir, "gone"), ""); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing project folder: %v", err)
	}
}

func TestOutsideOfTheProject(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "project")
	write(t, base, "outside/secret.txt", "from outside")
	write(t, dir, "sub/inside.txt", "from inside")

	refused := func(t *testing.T, name string) {
		t.Helper()
		if f, err := Read(dir, name, true); err == nil {
			t.Errorf("read %q: %+v", name, f)
		}
		if l, err := List(dir, name); err == nil {
			t.Errorf("listed %q: %q", name, names(l.Entries))
		}
	}
	for _, name := range []string{
		"..", "../outside", "../outside/secret.txt", "sub/../../outside/secret.txt", "sub/..", "sub/./inside.txt",
		"sub//inside.txt", "sub/", "/", "/etc", filepath.ToSlash(filepath.Join(base, "outside", "secret.txt")),
		"sub/inside.txt\x00", "a\x00b", strings.Repeat("a/", maxPath),
	} {
		if _, err := Read(dir, name, true); !errors.Is(err, files.ErrPath) {
			t.Errorf("read %q: %v", name, err)
		}
		if _, err := List(dir, name); name != "" && !errors.Is(err, files.ErrPath) {
			t.Errorf("list %q: %v", name, err)
		}
	}

	t.Run("links", func(t *testing.T) {
		link(t, dir, "relative", "../outside/secret.txt")
		link(t, dir, "absolute", filepath.ToSlash(filepath.Join(base, "outside", "secret.txt")))
		// os.Root refuses all absolute links, also the ones that stay inside.
		link(t, dir, "absolute-inside", filepath.ToSlash(filepath.Join(dir, "sub", "inside.txt")))
		link(t, dir, "folder", "../outside")
		link(t, dir, "sub/up", "..")
		link(t, dir, "chain", "relative")
		link(t, dir, "loop", "loop")
		for _, name := range []string{
			"relative", "absolute", "absolute-inside", "folder", "folder/secret.txt", "chain", "loop",
			"sub/up/relative", "sub/up/folder/secret.txt",
		} {
			refused(t, name)
		}

		link(t, dir, "ok", "sub/inside.txt")
		link(t, dir, "ok-folder", "sub")
		link(t, dir, "sub/back", "../sub/inside.txt")
		link(t, dir, "dangling", "nothing")
		for _, name := range []string{"ok", "ok-folder/inside.txt", "sub/back", "sub/up/ok", "sub/up/sub/up/ok"} {
			if f := read(t, dir, name, false); f.Text != "from inside" {
				t.Errorf("%s: %+v", name, f)
			}
		}
		if l, err := List(dir, "ok-folder"); err != nil || !slices.Equal(names(l.Entries), []string{"up/", "back", "inside.txt"}) {
			t.Errorf("%q %v", names(l.Entries), err)
		}
		// Only the links to folders of the project count as folders.
		l, err := List(dir, "")
		want := []string{"ok-folder/", "sub/", "absolute", "absolute-inside", "chain", "dangling", "folder", "loop", "ok", "relative"}
		if err != nil || !slices.Equal(names(l.Entries), want) {
			t.Errorf("%q %v", names(l.Entries), err)
		}
	})
}

func TestEncoding(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "latin1.txt", "caf\xe9 au lait")
	if f := read(t, dir, "latin1.txt", false); f.Text != "caf\uFFFD au lait" || !f.Replaced || f.Binary || f.Size != 12 {
		t.Errorf("%+v", f)
	}
	for name, content := range map[string]string{
		"zero":     "abc\x00def", // not "nul", which is a device on Windows
		"utf16":    "\xff\xfea\x00b\x00",
		"elf":      "\x7fELF\x02\x01\x01\x00\x00\x00",
		"late-nul": strings.Repeat("a", files.MaxSize-1) + "\x00" + "more",
	} {
		write(t, dir, name, content)
		if f := read(t, dir, name, false); f != (files.File{Binary: true, Size: int64(len(content))}) {
			t.Errorf("%s: %d bytes of text, %v %v %v", name, len(f.Text), f.Binary, f.Truncated, f.Size)
		}
	}

	write(t, dir, "full", strings.Repeat("a", files.MaxSize))
	if f := read(t, dir, "full", false); len(f.Text) != files.MaxSize || f.Truncated {
		t.Errorf("%d %v", len(f.Text), f.Truncated)
	}
	write(t, dir, "over", strings.Repeat("a", files.MaxSize+1))
	if f := read(t, dir, "over", false); len(f.Text) != files.MaxSize || !f.Truncated || f.Size != files.MaxSize+1 {
		t.Errorf("%d %v %d", len(f.Text), f.Truncated, f.Size)
	}
	// The cut must not make a UTF-8 file look like it is not one.
	for _, c := range []string{"é", "€", "😀"} {
		for start := files.MaxSize - len(c) + 1; start < files.MaxSize; start++ {
			write(t, dir, "cut", strings.Repeat("a", start)+c+"end")
			f := read(t, dir, "cut", false)
			if len(f.Text) != start || !f.Truncated || f.Replaced || !utf8.ValidString(f.Text) {
				t.Errorf("%s at %d: %d %v %v", c, start, len(f.Text), f.Truncated, f.Replaced)
			}
		}
	}
}

func TestHugeFiles(t *testing.T) {
	dir := t.TempDir()
	const size = 3 << 30
	// Sparse on Linux: only the start takes space.
	write(t, dir, "binary", "")
	write(t, dir, "text", strings.Repeat("a", files.MaxSize+1))
	for _, name := range []string{"binary", "text"} {
		if err := os.Truncate(filepath.Join(dir, name), size); err != nil {
			t.Skipf("cannot make a file of 3 GB: %v", err)
		}
	}
	for _, name := range []string{"binary", "text"} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		start := time.Now()
		f := read(t, dir, name, false)
		took := time.Since(start)
		runtime.ReadMemStats(&after)
		if took > time.Second {
			t.Errorf("%s took %v", name, took)
		}
		if used := after.TotalAlloc - before.TotalAlloc; used > 32<<20 {
			t.Errorf("%s allocated %d bytes", name, used)
		}
		if f.Size != size || f.Binary != (name == "binary") || f.Truncated != (name == "text") || len(f.Text) > files.MaxSize {
			t.Errorf("%s: %d %v %v %d", name, f.Size, f.Binary, f.Truncated, len(f.Text))
		}
	}
}

func TestManyFiles(t *testing.T) {
	dir := t.TempDir()
	for i := range 50_000 {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("f%05d", i)))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	// Folders come first, so that the limit does not hide them.
	write(t, dir, "zz/a", "")

	start := time.Now()
	l, err := List(dir, "")
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if took > 2*time.Second {
		t.Errorf("took %v", took)
	}
	if len(l.Entries) != files.MaxEntries || !l.Truncated {
		t.Fatalf("%d %v", len(l.Entries), l.Truncated)
	}
	if got := names(l.Entries[:3]); !slices.Equal(got, []string{"zz/", "f00000", "f00001"}) {
		t.Errorf("%q", got)
	}
}

func TestSecretNames(t *testing.T) {
	for _, p := range []string{
		".env", ".ENV", "app/.env.local", ".env.production", "prod.env", ".envrc", "id_rsa", "keys/id_ed25519",
		"server.key", "cert.PEM", "a.p12", "a.pfx", "putty.ppk", "release.jks", "vault.kdbx", ".netrc", ".npmrc",
		".git-credentials", "home/.aws/credentials", "credentials.json", "secrets.yaml", "terraform.tfstate",
		"prod.tfvars", ".ssh/work", ".kube/config", ".docker/config.json",
		".env~", ".env_production", ".env-local", "id_rsa.bak", "id_rsa~", "server.key.old", ".env.orig",
		"terraform.tfstate.backup", "terraform.tfstate.1700000000.backup", ".git/config", "a/.git/modules/b/config",
		".git/config.bak", ".credentials.json", ".codex/auth.json", ".codex/auth.json.bak",
		// Spellings that a system without case sensitivity takes for the same name.
		"id_r\u017fa", ".\u017f\u017fh/work", "server.\u212aey", ".ENV_LOCAL",
	} {
		if !files.IsSecret(p) {
			t.Errorf("%q is not secret", p)
		}
	}
	for _, p := range []string{
		"env", "environment.ts", ".env.example", ".env.sample", ".env.template", "id_rsa.pub", ".ssh/id_rsa.pub",
		".ssh/known_hosts", ".ssh/config", "config", "src/config.json", "keys.ts", "credentials.go", "monkey",
		".environment", ".env.example~", ".env_example", ".env-sample", ".env.local.example", ".env.dist.bak",
		"prod.env.example", ".envrc.template", ".git/HEAD", "git/config", ".gitconfig", "auth.json",
		".codex/config.toml", ".ssh/known_hosts.old", ".ssh/id_rsa.pub.bak", "backup", "main.go.orig",
	} {
		if files.IsSecret(p) {
			t.Errorf("%q is secret", p)
		}
	}
}

func TestSecretFiles(t *testing.T) {
	const content = "TOKEN=do-not-show"
	dir := t.TempDir()
	write(t, dir, ".env", content)
	write(t, dir, "plain.txt", content)
	write(t, dir, ".aws/credentials", content)

	hidden := func(t *testing.T, dir, name string) {
		t.Helper()
		f := read(t, dir, name, false)
		f.LinkedTo = "" // see TestLinkedTo
		if f != (files.File{Secret: true, Size: int64(len(content))}) {
			t.Errorf("%s: %+v", name, f)
		}
		if f := read(t, dir, name, true); f.Text != content || !f.Secret {
			t.Errorf("%s revealed: %+v", name, f)
		}
	}
	hidden(t, dir, ".env")
	hidden(t, dir, ".aws/credentials")
	if f := read(t, dir, "plain.txt", false); f.Secret || f.Text != content {
		t.Errorf("%+v", f)
	}
	// Some names are only secret because of the folder, which can be the project itself.
	ssh := filepath.Join(t.TempDir(), ".ssh")
	write(t, ssh, "work", content)
	hidden(t, ssh, "work")

	t.Run("links", func(t *testing.T) {
		// Another name for a secret file keeps it covered, and so does a secret name for a link.
		link(t, dir, "notes.txt", ".env")
		link(t, dir, "again.txt", "notes.txt")
		link(t, dir, "folder", ".aws")
		link(t, dir, "server.key", "plain.txt")
		link(t, dir, "through", "server.key")
		for _, name := range []string{"notes.txt", "again.txt", "folder/credentials", "server.key", "through"} {
			hidden(t, dir, name)
		}
	})
}

func TestLinkedTo(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "env/dev.env", "A=1")
	write(t, dir, "notes.txt", "hello")
	link(t, dir, ".env", "env/dev.env")
	link(t, dir, "config", "env")
	for name, want := range map[string]string{
		"notes.txt": "", "env/dev.env": "",
		".env": "env/dev.env", "config/dev.env": "env/dev.env",
	} {
		// Also without the text, so that the page knows it before it asks to see the file.
		for _, reveal := range []bool{false, true} {
			if f := read(t, dir, name, reveal); f.LinkedTo != want {
				t.Errorf("%s leads to %q, want %q", name, f.LinkedTo, want)
			}
		}
	}
}

// A secret folder can stand in the middle of where a link leads, and be a link itself.
func TestSecretFoldersThroughLinks(t *testing.T) {
	const content = "TOKEN=do-not-show"
	dir := t.TempDir()
	write(t, dir, "dotfiles/kube/config", content)
	write(t, dir, "dotfiles/ssh/work", content)
	write(t, dir, "dotfiles/docker/config.json", content)
	write(t, dir, "dotfiles/kube/notes", content)
	link(t, dir, ".kube", "dotfiles/kube")
	link(t, dir, ".ssh", "dotfiles/ssh")
	link(t, dir, ".docker", "dotfiles/docker")
	link(t, dir, "readme", ".kube/config")
	link(t, dir, "todo", ".ssh/work")
	link(t, dir, "again", "todo")
	link(t, dir, "settings", ".docker/config.json")
	link(t, dir, "alias", ".kube")
	link(t, dir, "far", "alias/config")
	link(t, dir, "notes", ".kube/notes")
	for _, name := range []string{"readme", "todo", "again", "settings", "far", ".kube/config", "alias/config"} {
		if f := read(t, dir, name, false); !f.Secret || f.Text != "" {
			t.Errorf("%s: %+v", name, f)
		}
	}
	// Not everything in such a folder is secret.
	if f := read(t, dir, "notes", false); f.Secret || f.Text != content {
		t.Errorf("%+v", f)
	}
}

func TestCoveredAsOpened(t *testing.T) {
	for _, c := range []struct {
		folder, file, resolved string
		err                    error
		covered                bool
	}{
		{folder: "/Users/x/p", file: "/Users/x/p/sub/a.txt", resolved: "sub/a.txt"},
		{folder: "/Users/x/p", file: "/Users/x/p/Sub/A.txt", resolved: "sub/a.txt"},
		{folder: "/", file: "/a.txt", resolved: "a.txt"},
		// The system does not tell.
		{resolved: "a.txt", err: errors.New("no"), covered: true},
		// A short name, or a link that was put there after the check.
		{folder: "/p", file: "/p/.env", resolved: "ENV~1", covered: true},
		{folder: "/p", file: "/p/other/a.txt", resolved: "a.txt", covered: true},
		{folder: "/p", file: "/p/dotfiles/kube/config", resolved: "config", covered: true},
		{folder: "/p", file: "/p/.env", resolved: ".env", covered: true},
		{folder: "/x/.ssh", file: "/x/.ssh/work", resolved: "work", covered: true},
	} {
		if got := coveredAsOpened(c.folder, c.file, c.err, c.resolved); got != c.covered {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestDeepNames(t *testing.T) {
	dir := t.TempDir()
	if _, err := Read(dir, strings.Repeat("a/", maxParts)+"a", false); !errors.Is(err, files.ErrPath) {
		t.Error(err)
	}
}

func TestManyLinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "sub/a", "")
	link(t, dir, "0", "sub")
	for i := range maxFollowed + 100 {
		link(t, dir, fmt.Sprintf("l%05d", i), "sub")
	}
	l, err := List(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	folders := 0
	for _, e := range l.Entries {
		if e.Dir {
			folders++
		}
	}
	// The folder sub, and the followed links. The others are all there, as files.
	if folders > maxFollowed+1 || folders < 2 || len(l.Entries) != maxFollowed+102 || l.Truncated {
		t.Errorf("%d folders of %d, %v", folders, len(l.Entries), l.Truncated)
	}
}

// File names and contents must not end up in a log: errors are logged by the app.
func TestNoNamesInLogsOrErrors(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer func() {
		slog.SetDefault(before)
		log.SetOutput(os.Stderr)
	}()

	dir := t.TempDir()
	write(t, dir, "hush/quiet-name", "quiet-content")
	read(t, dir, "hush/quiet-name", false)
	var errs []error
	for _, name := range []string{"hush", "quiet-gone", "hush/quiet-name/x", "../quiet-name"} {
		_, err := Read(dir, name, false)
		errs = append(errs, err)
	}
	for _, name := range []string{"hush/quiet-name", "quiet-gone"} {
		_, err := List(dir, name)
		errs = append(errs, err)
	}
	_, err := List(filepath.Join(dir, "quiet-project"), "")
	errs = append(errs, err)
	for _, err := range errs {
		if err == nil || strings.Contains(err.Error(), "quiet") || strings.Contains(err.Error(), "hush") {
			t.Errorf("error: %v", err)
		}
	}
	if logged.Len() > 0 {
		t.Errorf("logged: %s", logged.String())
	}
}

func TestIsFile(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "secret.txt", "x")
	dir := t.TempDir()
	write(t, dir, "src/cart.ts", "x")
	write(t, dir, "a b.ts", "x")
	// A secret file is a link too: opening it shows it covered.
	write(t, dir, ".env", "x")
	link(t, dir, "inside", "src/cart.ts")
	link(t, dir, "folder", "src")
	link(t, dir, "out", filepath.Join(outside, "secret.txt"))
	link(t, dir, "up", "../"+filepath.Base(outside)+"/secret.txt")
	link(t, dir, "broken", "nothing")

	for _, name := range []string{"src/cart.ts", "a b.ts", ".env", "inside", "folder/cart.ts"} {
		if !IsFile(dir, name) {
			t.Errorf("%q is a file", name)
		}
	}
	for _, name := range []string{
		"", ".", "src", "folder", "nothing", "src/nothing", "src/cart.ts/x", "out", "up", "broken",
		"../secret.txt", "src/../../" + filepath.Base(outside) + "/secret.txt",
		filepath.ToSlash(filepath.Join(outside, "secret.txt")), filepath.ToSlash(filepath.Join(dir, "src/cart.ts")),
		"src/cart.ts\x00", strings.Repeat("a/", 3000) + "a",
	} {
		if IsFile(dir, name) {
			t.Errorf("%q is not a file to open", name)
		}
	}
	if IsFile("", "src/cart.ts") || IsFile(filepath.Join(dir, "nothing"), "src/cart.ts") {
		t.Error("there is no project folder")
	}
}
