package settings

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/session"
)

func load(t *testing.T, body string) (Settings, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	return s, path, err
}

func TestMissingFileGivesDefaults(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil || s != Default() {
		t.Fatal(s, err)
	}
	if err := s.Check(Settings{}); err != nil {
		t.Fatal("the defaults are invalid: ", err)
	}
}

// Other computers can only connect after the user has turned that on.
func TestRemoteAccessIsOffByDefault(t *testing.T) {
	if Default().RemoteAccess {
		t.Error("it is on by default")
	}
	for _, body := range []string{"", "{", `{}`, `{"theme":"light"}`, `{"remoteAccess":"true"}`, `{"remoteAccess":1}`, `{"remoteAccess":null}`} {
		if s, _, _ := load(t, body); s.RemoteAccess {
			t.Errorf("%q turns it on", body)
		}
	}
}

func TestMissingAndInvalidValuesGetDefaults(t *testing.T) {
	got, _, err := load(t, `{"theme":"light","fontSize":500,"scrollback":2000,"font":"a\", b",
		"kind":"vim","claude":{"model":"opus"},"codex":{"permissionMode":"plan"},"programs":{"claude":"/gone"}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := Default()
	want.Theme, want.Scrollback, want.Claude.Model = Light, 2000, "opus"
	// A program that is gone is kept: opening a terminal says what is wrong.
	want.Programs.Claude = "/gone"
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestCorruptFileIsKept(t *testing.T) {
	for _, body := range []string{"{corrupt", `{"theme":"light","fontSize":"big"}`} {
		s, path, err := load(t, body)
		if err == nil || s != Default() {
			t.Errorf("%s: %+v %v", body, s, err)
		}
		if b, err := os.ReadFile(path + ".corrupt"); string(b) != body {
			t.Error(string(b), err)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	exe, err := os.Executable() // any program that exists
	if err != nil {
		t.Fatal(err)
	}
	want := Settings{
		Theme: System, Font: "Fira Code", FontSize: 16, Scrollback: 50_000, Kind: session.Shell,
		Claude: Agent{"opus", session.DefaultMode}, Codex: Agent{"", session.AutoMode}, Programs: Programs{Shell: exe},
	}
	if err := want.Check(Default()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new", "settings.json")
	if err := want.Save(path); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || got != want {
		t.Errorf("got %+v, want %+v (%v)", got, want, err)
	}
}

func TestCheck(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Settings){
		"theme":            func(s *Settings) { s.Theme = "" },
		"font":             func(s *Settings) { s.Font = `x", serif` },
		"small font":       func(s *Settings) { s.FontSize = 7 },
		"scrollback":       func(s *Settings) { s.Scrollback = 0 },
		"kind":             func(s *Settings) { s.Kind = "" },
		"model":            func(s *Settings) { s.Claude.Model = "--x" },
		"mode":             func(s *Settings) { s.Codex.PermissionMode = "plan" },
		"relative program": func(s *Settings) { s.Programs.Claude = "claude" },
		"missing program":  func(s *Settings) { s.Programs.Codex = file + "x" },
		"not executable":   func(s *Settings) { s.Programs.Shell = file },
		"folder":           func(s *Settings) { s.Programs.Shell = filepath.Dir(file) },
	} {
		s := Default()
		change(&s)
		if s.Check(Default()) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A program that has since been uninstalled does not block other changes.
	old := Default()
	old.Programs.Claude = "/gone"
	s := old
	s.FontSize = 14
	if err := s.Check(old); err != nil {
		t.Error(err)
	}
}

func TestParseFonts(t *testing.T) {
	got := parseFonts("100|Ubuntu Mono\n100|Ubuntu Mono\n|Noto Sans Mono\n0|Arial\n|Geist\n90|iosevka Term\n100|Bad\", x\n\n")
	if want := []string{"iosevka Term", "Noto Sans Mono", "Ubuntu Mono"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
