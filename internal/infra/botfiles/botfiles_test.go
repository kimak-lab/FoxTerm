package botfiles

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	"foxterm/internal/domain/bot"
)

func TestChats(t *testing.T) {
	s := Store(filepath.Join(t.TempDir(), "bots"))
	id := rand.Text()
	if items, err := s.Load(id); err != nil || len(items) != 0 {
		t.Errorf("%v, %v", items, err)
	}
	want := []bot.Item{
		{ID: 1, Kind: bot.Asked, At: time.Now().UTC().Truncate(time.Second), Text: "Hi"},
		{ID: 2, Kind: bot.Permission, Request: &bot.Request{Text: "rm <x>", State: bot.Refused, Complete: true}},
	}
	if err := s.Save(id, want); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(id); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v", got, err)
	}
	file := filepath.Join(string(s), "chats", id+".json")
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(id); err == nil {
		t.Error("read a damaged file")
	}
	for range 2 {
		if err := s.Delete(id); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("still there")
	}
	folder, err := s.Folder(id)
	if info, statErr := os.Stat(folder); err != nil || statErr != nil || !info.IsDir() {
		t.Errorf("%s, %v, %v", folder, err, statErr)
	}
}

func TestIDsAreNoPaths(t *testing.T) {
	s := Store(t.TempDir())
	for _, id := range []string{"", ".", "..", "../../x", "A/B", `A\B`, "abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ.json"} {
		if _, err := s.Load(id); err == nil {
			t.Errorf("loaded %q", id)
		}
		if s.Save(id, nil) == nil || s.Delete(id) == nil {
			t.Errorf("wrote %q", id)
		}
		if _, err := s.Folder(id); err == nil {
			t.Errorf("made %q", id)
		}
	}
}
