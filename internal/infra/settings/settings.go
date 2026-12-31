// Package settings keeps the settings in a file, and checks them against the programs of this computer.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/settings"
	"foxterm/internal/infra/browser"
	"foxterm/internal/infra/editor"
	"foxterm/internal/infra/storage"
)

// Load reads the settings. Whatever is missing or invalid gets its default, and the settings
// returned with an error can be used too.
func Load(path string) (settings.Settings, error) {
	s := settings.Default()
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, fmt.Errorf("cannot read the settings: %w", err)
	}
	if err := json.Unmarshal(body, &s); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		return settings.Default(), errors.Join(
			fmt.Errorf("settings are corrupt, moved to %s.corrupt: %w", path, err),
			os.Rename(path, path+".corrupt"),
		)
	}
	for _, wrong := range s.Repair() {
		log.Printf("setting ignored: %v", wrong)
	}
	return s, nil
}

// AgentTools only reads which tools the user has turned on or off, for a process that is not the app. Unlike Load, it never
// changes anything, also not if the file is corrupt.
func AgentTools(path string) (agenttools.Choices, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var s struct {
		AgentTools agenttools.Choices `json:"agentTools"`
	}
	err = json.Unmarshal(body, &s)
	return s.AgentTools, err
}

// Save stores the settings.
func Save(path string, s settings.Settings) error {
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return storage.WriteFile(path, body)
}

// Check reports what is wrong with settings that are about to replace old. A program is only
// checked if it changes, so that one that has since been uninstalled does not block the rest.
func Check(s, old settings.Settings) error {
	if err := s.Check(); err != nil {
		return err
	}
	for _, p := range [][2]string{
		{s.Programs.Claude, old.Programs.Claude},
		{s.Programs.Codex, old.Programs.Codex},
		{s.Programs.Shell, old.Programs.Shell},
	} {
		if p[0] == "" || p[0] == p[1] {
			continue
		}
		if !filepath.IsAbs(p[0]) {
			return fmt.Errorf("The program must be an absolute path: %s", p[0])
		}
		if _, err := exec.LookPath(p[0]); err != nil {
			return fmt.Errorf("This is not a program that can be run: %s", p[0])
		}
	}
	for id, p := range s.Editors.Programs {
		if p == "" || p == old.Editors.Programs[id] {
			continue
		}
		if err := editor.Check(p); err != nil {
			return err
		}
	}
	if p := s.Programs.Browser; p != "" && p != old.Programs.Browser {
		return browser.Check(p)
	}
	return nil
}
