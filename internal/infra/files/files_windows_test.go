package files

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"foxterm/internal/domain/files"
)

func TestNamesOfWindows(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".env", "x")
	write(t, dir, "sub/a.txt", "x")
	for _, name := range []string{
		"NUL", "nul", "CON", "COM1", "LPT1", "AUX", "sub/NUL", "CONIN$",
		"C:/Windows", "C:", `\Windows`, `..\..`, `sub\..\..`, `sub\a.txt`, "sub/a.txt:stream", "sub/a.txt::$DATA",
		".env.", ".env ", "sub./a.txt", "sub /a.txt",
	} {
		if f, err := Read(dir, name, true); !errors.Is(err, files.ErrPath) {
			t.Errorf("read %q: %+v %v", name, f, err)
		}
		if _, err := List(dir, name); !errors.Is(err, files.ErrPath) {
			t.Errorf("list %q: %v", name, err)
		}
	}
}

// Junctions need no rights, unlike symlinks, and are always absolute.
func TestJunctions(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "project")
	write(t, base, "outside/secret.txt", "from outside")
	write(t, dir, "a.txt", "x")
	out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(dir, "junction"), filepath.Join(base, "outside")).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if f, err := Read(dir, "junction/secret.txt", true); err == nil {
		t.Errorf("read through a junction: %+v", f)
	}
	if l, err := List(dir, "junction"); err == nil {
		t.Errorf("listed a junction: %q", names(l.Entries))
	}
}

// A file whose real name Windows does not tell could be any file, also .env under its short name.
func TestUnknownRealName(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "a.txt", "x")
	if f := read(t, dir, "a.txt", false); f.Secret || f.Text != "x" {
		t.Fatalf("%+v", f)
	}
	before := finalPathName
	defer func() { finalPathName = before }()
	finalPathName = func(windows.Handle, *uint16, uint32, uint32) (uint32, error) {
		return 0, windows.ERROR_INVALID_FUNCTION
	}
	if f := read(t, dir, "a.txt", false); !f.Secret || f.Text != "" {
		t.Errorf("%+v", f)
	}
	if f := read(t, dir, "a.txt", true); f.Text != "x" {
		t.Errorf("%+v", f)
	}
}

func TestShortNames(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".env", "TOKEN=do-not-show")
	long, err := windows.UTF16PtrFromString(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 1000)
	n, err := windows.GetShortPathName(long, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	short := filepath.Base(windows.UTF16ToString(buf[:n]))
	if strings.EqualFold(short, ".env") {
		t.Skip("short names are turned off")
	}
	if f := read(t, dir, short, false); !f.Secret || f.Text != "" {
		t.Errorf("%s: %+v", short, f)
	}
}
