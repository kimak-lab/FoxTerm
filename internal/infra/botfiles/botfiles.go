// Package botfiles keeps the chats with bots on this computer.
package botfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"foxterm/internal/domain/bot"
	"foxterm/internal/infra/storage"
)

// Store is a folder that only the user can read. It implements bot.Chats, and has:
//
//	chats/ID.json   what was said in a chat
//	work/ID         the folder of a bot, for its chats without a project
type Store string

// idRE is what the IDs of FoxTerm look like. Nothing else becomes part of a path.
var idRE = regexp.MustCompile(`^[A-Z0-9]{20,40}$`)

func (s Store) path(kind, id, end string) (string, error) {
	if !idRE.MatchString(id) {
		return "", fmt.Errorf("this is not an ID: %q", id)
	}
	return filepath.Join(string(s), kind, id+end), nil
}

type saved struct {
	Items []bot.Item `json:"items"`
}

func (s Store) Load(chat string) ([]bot.Item, error) {
	path, err := s.path("chats", chat, ".json")
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var file saved
	if err := json.Unmarshal(body, &file); err != nil {
		return nil, fmt.Errorf("The file of the chat is damaged: %s", path)
	}
	return file.Items, nil
}

func (s Store) Save(chat string, items []bot.Item) error {
	path, err := s.path("chats", chat, ".json")
	if err != nil {
		return err
	}
	body, err := json.Marshal(saved{items})
	if err != nil {
		return err
	}
	return storage.WriteFile(path, body)
}

func (s Store) Delete(chat string) error {
	path, err := s.path("chats", chat, ".json")
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s Store) Folder(id string) (string, error) {
	path, err := s.path("work", id, "")
	if err != nil {
		return "", err
	}
	return path, os.MkdirAll(path, 0o700)
}
