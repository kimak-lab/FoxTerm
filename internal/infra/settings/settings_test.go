package settings

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
)

func load(t *testing.T, body string) (settings.Settings, string, error) {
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
	if err != nil || !reflect.DeepEqual(s, settings.Default()) {
		t.Fatal(s, err)
	}
	if err := Check(s, settings.Settings{}); err != nil {
		t.Fatal("the defaults are invalid: ", err)
	}
}

// Other computers can only connect after the user has turned that on.
func TestRemoteAccessIsOffByDefault(t *testing.T) {
	if settings.Default().RemoteAccess {
		t.Error("it is on by default")
	}
	for _, body := range []string{"", "{", `{}`, `{"theme":"light"}`, `{"remoteAccess":"true"}`, `{"remoteAccess":1}`, `{"remoteAccess":null}`} {
		if s, _, _ := load(t, body); s.RemoteAccess {
			t.Errorf("%q turns it on", body)
		}
	}
}

func TestNotificationsAreOnByDefault(t *testing.T) {
	all := settings.Notifications{Enabled: true, Permission: true, Question: true, Send: true, Finished: true, Failed: true}
	if got := settings.Default().Notifications; !reflect.DeepEqual(got, all) {
		t.Errorf("default %+v", got)
	}
	// Also for a file that was written before there were notifications, or that only has some of them.
	for _, body := range []string{`{}`, `{"theme":"light"}`, `{"notifications":null}`, `{"notifications":{}}`} {
		if s, _, err := load(t, body); err != nil || !reflect.DeepEqual(s.Notifications, all) {
			t.Errorf("%s: %+v (%v)", body, s.Notifications, err)
		}
	}
	// Details and sound are off, also in a file that does not have them: the choices above are all on.
	want := all
	want.Finished, want.Details, want.Sound = false, true, true
	if s, _, err := load(t, `{"notifications":{"finished":false,"details":true,"sound":true,"unknown":1}}`); err != nil || !reflect.DeepEqual(s.Notifications, want) {
		t.Errorf("got %+v (%v)", s.Notifications, err)
	}
	// A value of the wrong type spoils the file, as for other settings.
	for _, body := range []string{`{"notifications":true}`, `{"notifications":{"enabled":"no"}}`} {
		if s, _, err := load(t, body); err == nil || !reflect.DeepEqual(s, settings.Default()) {
			t.Errorf("%s: %+v (%v)", body, s, err)
		}
	}
}

// An invalid choice for one computer does not take the others with it.
func TestInvalidChoiceOfSessionsIsDropped(t *testing.T) {
	s, _, err := load(t, `{"notifications":{"computers":{"a":"off","b":"some","c":"agents","d":null}}}`)
	want := map[string]settings.OtherSessions{"a": settings.NoSessions, "c": settings.AgentSessions}
	if err != nil || !maps.Equal(s.Notifications.Computers, want) {
		t.Errorf("%v (%v)", s.Notifications.Computers, err)
	}
}

func TestMissingAndInvalidValuesGetDefaults(t *testing.T) {
	got, _, err := load(t, `{"theme":"light","fontSize":500,"scrollback":2000,"font":"a\", b",
		"kind":"vim","claude":{"model":"opus"},"codex":{"permissionMode":"plan"},"programs":{"claude":"/gone"}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := settings.Default()
	want.Theme, want.Scrollback, want.Claude.Model = settings.Light, 2000, "opus"
	// A program that is gone is kept: opening a terminal says what is wrong.
	want.Programs.Claude = "/gone"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The browser is run later, so not even an edited file can make its path depend on the current folder.
func TestRelativeBrowserIsDropped(t *testing.T) {
	for _, path := range []string{"google-chrome", "./chrome", "../bin/brave"} {
		body := `{"theme":"light","programs":{"browser":"` + path + `","claude":"claude-next"}}`
		s, _, err := load(t, body)
		if err != nil || s.Programs.Browser != "" || s.Programs.Claude != "claude-next" || s.Theme != settings.Light {
			t.Errorf("%s: %+v (%v)", path, s, err)
		}
	}
}

func TestInvalidEditorsAreDropped(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path, _ := json.Marshal(exe)
	s, _, err := load(t, `{"editors":{"last":{"":"zed","pc":"vim","mac":"cursor"},"programs":{"zed":`+string(path)+`,"cursor":"cursor","vim":"/usr/bin/vim"}}}`)
	want := settings.Editors{
		Last: map[string]editor.ID{"": editor.Zed, "mac": editor.Cursor}, Programs: map[editor.ID]string{editor.Zed: exe},
	}
	if err != nil || !reflect.DeepEqual(s.Editors, want) {
		t.Errorf("got %+v (%v)", s.Editors, err)
	}
}

func TestCorruptFileIsKept(t *testing.T) {
	for _, body := range []string{"{corrupt", `{"theme":"light","fontSize":"big"}`} {
		s, path, err := load(t, body)
		if err == nil || !reflect.DeepEqual(s, settings.Default()) {
			t.Errorf("%s: %+v %v", body, s, err)
		}
		if b, err := os.ReadFile(path + ".corrupt"); string(b) != body {
			t.Error(string(b), err)
		}
	}
}

// A file from before the app had languages follows the system, and a language that the app does not have does too.
func TestLoadLanguage(t *testing.T) {
	for body, want := range map[string]locale.Lang{`{"theme":"light"}`: locale.System, `{"locale":"id"}`: locale.Indonesian, `{"locale":"fr"}`: locale.System} {
		if s, _, err := load(t, body); err != nil || s.Locale != want {
			t.Errorf("%s: %q, want %q (%v)", body, s.Locale, want, err)
		}
	}
}

func TestSaveAndLoad(t *testing.T) {
	exe, err := os.Executable() // any program that exists
	if err != nil {
		t.Fatal(err)
	}
	want := settings.Settings{
		Theme: settings.System, Locale: locale.Indonesian, Font: "Fira Code", FontSize: 16, Scrollback: 50_000, Kind: session.Shell, RemotePort: 30_000,
		Claude: settings.Agent{Model: "opus", PermissionMode: session.DefaultMode}, Codex: settings.Agent{Model: "", PermissionMode: session.AutoMode}, Programs: settings.Programs{Shell: exe, Browser: exe},
		Notifications: settings.Notifications{Enabled: true, Send: true, Details: true, Sound: true,
			Muted:     []settings.MutedProject{{ID: "one", Name: "playground"}, {ID: "pc:two", Name: "api"}},
			Computers: map[string]settings.OtherSessions{"pc": settings.AgentSessions, "other": settings.NoSessions}},
		Editors: settings.Editors{Last: map[string]editor.ID{"": editor.Cursor}, Programs: map[editor.ID]string{editor.Zed: exe}},
	}
	if err := Check(want, settings.Default()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new", "settings.json")
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v (%v)", got, want, err)
	}
}

func TestCheck(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*settings.Settings){
		"theme":            func(s *settings.Settings) { s.Theme = "" },
		"language":         func(s *settings.Settings) { s.Locale = "fr" },
		"font":             func(s *settings.Settings) { s.Font = `x", serif` },
		"small font":       func(s *settings.Settings) { s.FontSize = 7 },
		"scrollback":       func(s *settings.Settings) { s.Scrollback = 0 },
		"kind":             func(s *settings.Settings) { s.Kind = "" },
		"model":            func(s *settings.Settings) { s.Claude.Model = "--x" },
		"mode":             func(s *settings.Settings) { s.Codex.PermissionMode = "plan" },
		"relative program": func(s *settings.Settings) { s.Programs.Claude = "claude" },
		"missing program":  func(s *settings.Settings) { s.Programs.Codex = file + "x" },
		"not executable":   func(s *settings.Settings) { s.Programs.Shell = file },
		"folder":           func(s *settings.Settings) { s.Programs.Shell = filepath.Dir(file) },
		"relative browser": func(s *settings.Settings) { s.Programs.Browser = "google-chrome" },
		"missing browser":  func(s *settings.Settings) { s.Programs.Browser = file + "x" },
		"not a browser":    func(s *settings.Settings) { s.Programs.Browser = file },
		"unknown editor":   func(s *settings.Settings) { s.Editors.Last = map[string]editor.ID{"": "vim"} },
		"relative editor":  func(s *settings.Settings) { s.Editors.Programs = map[editor.ID]string{editor.Zed: "zed"} },
		"missing editor":   func(s *settings.Settings) { s.Editors.Programs = map[editor.ID]string{editor.Zed: file + "x"} },
		"not an editor":    func(s *settings.Settings) { s.Editors.Programs = map[editor.ID]string{editor.Zed: file} },
		"other sessions": func(s *settings.Settings) {
			s.Notifications.Computers = map[string]settings.OtherSessions{"pc": "some"}
		},
	} {
		s := settings.Default()
		change(&s)
		if Check(s, settings.Default()) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// A program that has since been uninstalled does not block other changes.
	old := settings.Default()
	old.Programs.Claude = "/gone"
	old.Programs.Browser = filepath.Join(filepath.Dir(file), "gone")
	old.Editors.Programs = map[editor.ID]string{editor.Zed: old.Programs.Browser}
	s := old
	s.FontSize = 14
	if err := Check(s, old); err != nil {
		t.Error(err)
	}
}

func TestParseFonts(t *testing.T) {
	got := parseFonts("100|Ubuntu Mono\n100|Ubuntu Mono\n|Noto Sans Mono\n0|Arial\n|Geist\n90|iosevka Term\n100|Bad\", x\n\n")
	if want := []string{"iosevka Term", "Noto Sans Mono", "Ubuntu Mono"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// A tool that this version does not have is forgotten, and the other choices stay.
func TestUnknownToolIsForgotten(t *testing.T) {
	s, _, err := load(t, `{"agentTools":{"stop":false,"from_the_future":true}}`)
	if err != nil || !reflect.DeepEqual(s.AgentTools, agenttools.Choices{agenttools.Stop: false}) {
		t.Errorf("%+v %v", s.AgentTools, err)
	}
	if err := Check(settings.Settings{AgentTools: agenttools.Choices{"x": true}}, s); err == nil {
		t.Error("an unknown tool was accepted")
	}
}
