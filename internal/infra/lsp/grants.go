package lsp

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/infra/storage"
)

// A grant is what the user allows: these programs may run on a project while it is in this folder.
// Only the app window may give one.
//
// The list is a file in the data folder. A program that runs as the user, such as an agent that may
// write any file, can write it too. So it is kept with a code (HMAC-SHA-256) of a key in another file,
// which is new every time the list is saved, as for the browser profiles: writing the list alone allows
// nothing. This is not a boundary against a program that can run code as the user. The list is read
// once, so changing the file does nothing while FoxTerm runs.

const (
	grantsFile    = "grants.json"
	grantsKeyFile = "grants.key"
	grantsKeySize = 32
)

const (
	warnDamaged = "The list of projects with language support is damaged, or was changed outside FoxTerm. It is off everywhere until you turn it on again."
	warnUnread  = "The list of projects with language support cannot be read, so it is off everywhere."
)

type grant struct {
	Folder   string        `json:"folder"`
	Programs []lsp.Program `json:"programs"`
}

type grantsOnDisk struct {
	Projects map[string]grant `json:"projects"` // by the ID of the project
	Code     []byte           `json:"code,omitempty"`
}

var errDamaged = errors.New("the list is damaged")

// loadGrants returns what is allowed. A list that cannot be used allows nothing, and warning says why.
func loadGrants(folder string) (list map[string]grant, warning string) {
	disk, err := readGrants(folder)
	switch {
	case errors.Is(err, errDamaged):
		return map[string]grant{}, warnDamaged
	case err != nil:
		return map[string]grant{}, warnUnread
	case disk.Projects == nil:
		return map[string]grant{}, ""
	}
	return disk.Projects, ""
}

func readFile(name string) ([]byte, error) {
	if info, err := os.Lstat(name); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errDamaged
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 4<<20))
}

func readGrants(folder string) (grantsOnDisk, error) {
	var disk, none grantsOnDisk
	body, err := readFile(filepath.Join(folder, grantsFile))
	if errors.Is(err, fs.ErrNotExist) {
		// A key without its list: something has deleted the list.
		switch _, err := os.Lstat(filepath.Join(folder, grantsKeyFile)); {
		case errors.Is(err, fs.ErrNotExist):
			return none, nil
		case err != nil:
			return none, err
		}
		return none, errDamaged
	} else if err != nil {
		return none, err
	}
	if json.Unmarshal(body, &disk) != nil {
		return none, errDamaged
	}
	key, err := readFile(filepath.Join(folder, grantsKeyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return none, errDamaged
	} else if err != nil {
		return none, err
	}
	code, err := codeOf(key, disk)
	if err != nil || len(key) != grantsKeySize || !hmac.Equal(code, disk.Code) {
		return none, errDamaged
	}
	return disk, nil
}

func codeOf(key []byte, disk grantsOnDisk) ([]byte, error) {
	disk.Code = nil
	body, err := json.Marshal(disk)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return mac.Sum(nil), nil
}

// saveGrants writes the list with a new key, so that what was there before cannot be put back by
// itself. If only one of the two files is written, the list allows nothing.
func saveGrants(folder string, list map[string]grant) error {
	key := make([]byte, grantsKeySize)
	rand.Read(key)
	disk := grantsOnDisk{Projects: list}
	code, err := codeOf(key, disk)
	if err != nil {
		return err
	}
	disk.Code = code
	body, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	if err := storage.WriteFile(filepath.Join(folder, grantsKeyFile), key); err != nil {
		return err
	}
	return storage.WriteFile(filepath.Join(folder, grantsFile), body)
}
