package bootstrap

import (
	"context"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"

	"foxterm/internal/adapter/editorgate"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/ui"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
	localgate "foxterm/internal/infra/editorgate"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/sessions"
)

type gateParts struct {
	exe string
	// folder is where FoxTerm keeps its settings of ssh.
	folder    string
	window    *ui.App
	manager   *sessions.Manager
	computers *client.Computers
	log       access.Log
}

// newGate connects the gate for editors with the system and with the other computers.
func newGate(p gateParts) (*editorgate.Gate, error) {
	path, err := socket.EditorPath()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	self := p.exe
	if real, err := filepath.EvalSymlinks(self); err == nil {
		self = real
	}
	settings := localgate.SSHConfig{Folder: p.folder, User: filepath.Join(home, ".ssh", "config"), Program: p.exe, Socket: path}
	gate, err := editorgate.New(editorgate.Config{
		Listen: func() (net.Listener, error) { return localgate.Listen(path) },
		Origin: func(c net.Conn) (editor.Origin, string, error) {
			chain, err := localgate.Chain(c, func(pid int) bool { return p.manager.HasAgent([]int{pid}) })
			if err != nil {
				return editor.Origin{}, "", err
			}
			// The first one is FoxTerm, and the last ones are the desktop.
			var names []string
			for _, program := range chain[1:min(len(chain), 6)] {
				names = append(names, program.Name())
			}
			origin, err := editor.FindOrigin(chain, filepath.ToSlash(self), localgate.Roots(p.window.EditorsFound()))
			return origin, strings.Join(names, " < "), err
		},
		Connect: func(ctx context.Context, computer string, id editor.ID, again bool) (editorgate.Link, error) {
			c, err := p.computers.Get(computer)
			if err != nil {
				return nil, err
			}
			link, err := c.OpenEditor(ctx, id, again)
			if client.IsEditorStopped(err) {
				return nil, editorgate.ErrStopped
			} else if err != nil {
				return nil, err
			}
			return link, nil
		},
		Settings: settings.Set, Name: p.computers.Name, Log: p.log.Add, OnChange: p.window.EditorsChanged,
	})
	if err != nil {
		return nil, err
	}
	on, err := p.computers.WithEditors()
	if err == nil {
		err = gate.SetComputers(on)
	}
	if err != nil {
		// Everything else works without it.
		log.Printf("cannot let editors open projects of other computers: %v", err)
	}
	return gate, nil
}
