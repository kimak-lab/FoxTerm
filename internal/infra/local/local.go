// Package local has the ports of the sessions for this computer.
package local

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/emulator"
)

// Ports runs the programs on this computer.
func Ports(cfg agentcli.Config) session.Ports {
	return session.Ports{
		Programs:    agentcli.New(cfg),
		NewEmulator: func(cols, rows int) session.Emulator { return emulator.New(cols, rows) },
		Folders:     Folders{},
	}
}

// Folders implements session.Folders.
type Folders struct{}

func (Folders) Check(path string) error {
	if st, err := os.Stat(path); !filepath.IsAbs(path) || err != nil || !st.IsDir() {
		return fmt.Errorf("The working folder must be an absolute path to an existing folder: %s", path)
	}
	return nil
}

func (Folders) Gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func (Folders) Resolve(path string) (string, error) { return filepath.EvalSymlinks(path) }
