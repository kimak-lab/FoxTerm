package ui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	locallsp "foxterm/internal/infra/lsp"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/sessions"
)

// Permissions of language support are for projects of this computer, and for the folder that they
// were given in.
func TestLanguageService(t *testing.T) {
	base := t.TempDir()
	// A gopls and a go that are never run: nothing is asked of a server here.
	bin := filepath.Join(base, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	for _, name := range []string{"gopls", "go"} {
		if err := os.WriteFile(filepath.Join(bin, name+suffix), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	manager, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{}), Store: storage.At(filepath.Join(base, "projects.json"))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Shutdown)
	folder, moved := filepath.Join(base, "shop"), filepath.Join(base, "moved")
	for _, dir := range []string{folder, moved} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	project, err := manager.CreateProject("shop", folder)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + bin, "HOME=" + filepath.Join(base, "home"), "USERPROFILE=" + filepath.Join(base, "home")}
	servers := locallsp.NewManager(locallsp.Config{
		Folder: filepath.Join(base, "data", "language"), Env: env, Projects: manager.Projects, OnChange: func(string, bool) {},
	})
	defer servers.Close()
	s := &LanguageService{servers: servers}

	gopls := func() lsp.Server {
		t.Helper()
		status, err := s.Status(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		return status.Servers[0]
	}
	if g := gopls(); g.Allowed || g.State != lsp.Off || g.Problem != "" {
		t.Fatalf("%+v", g)
	}
	if _, err := s.Hover(t.Context(), project.ID, "main.go", 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
		t.Error(err)
	}
	program := gopls().Program
	if err := s.Allow("another-computer:"+project.ID, folder, []lsp.Program{program}); !errors.Is(err, lsp.ErrNoProject) {
		t.Error(err)
	}
	if err := s.Allow(project.ID, folder, []lsp.Program{program}); err != nil {
		t.Fatal(err)
	}
	if g := gopls(); !g.Allowed || g.State != lsp.Stopped {
		t.Errorf("%+v", g)
	}
	// An agent can move a project with update_project. Moving it back does not give it back.
	if _, err := manager.UpdateProject("shop", "", moved); err != nil {
		t.Fatal(err)
	}
	servers.Enforce()
	if _, err := manager.UpdateProject("shop", "", folder); err != nil {
		t.Fatal(err)
	}
	servers.Enforce()
	if g := gopls(); g.Allowed {
		t.Errorf("%+v", g)
	}
}

// The methods of the service are what the page can call.
func TestLanguageServiceMethods(t *testing.T) {
	var got []string
	for i := range reflect.TypeFor[*LanguageService]().NumMethod() {
		got = append(got, reflect.TypeFor[*LanguageService]().Method(i).Name)
	}
	want := []string{"Allow", "Definition", "Diagnostics", "Hover", "Status", "Stop", "TurnOff"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
