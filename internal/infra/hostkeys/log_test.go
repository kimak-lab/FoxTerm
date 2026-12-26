package hostkeys

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/access"
)

func TestLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	l := openLog(path)
	if list, err := l.Recent(5); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	now := time.Now()
	l.Add(access.Event{Time: now.Add(-91 * 24 * time.Hour), Event: "old"})
	l.Add(access.Event{Time: now.Add(-89 * 24 * time.Hour), Event: "kept"})
	for range 3 {
		l.Add(access.Event{Event: "connect", Result: "ok", Device: "a\nb"})
	}
	names := func() (out []string) {
		list, err := l.Recent(100)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			out = append(out, e.Event)
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{"connect", "connect", "connect", "kept", "old"}) {
		t.Error(got)
	}
	if list, err := l.Recent(2); err != nil || len(list) != 2 {
		t.Error(list, err)
	}

	l = openLog(path) // the next start of the app
	l.Add(access.Event{Event: "last"})
	if got := names(); !slices.Equal(got, []string{"last", "connect", "connect", "connect", "kept"}) {
		t.Error(got)
	}
}

func TestLogSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	line, _ := json.Marshal(access.Event{Time: time.Now(), Event: strings.Repeat("x", 1000)})
	line = append(line, '\n')
	if err := os.WriteFile(path, slices.Repeat(line, maxLogSize/len(line)+10), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openLog(path)
	l.Add(access.Event{Event: "last"})
	st, err := os.Stat(path)
	if err != nil || st.Size() > keptLogSize+1000 || st.Size() < keptLogSize-2*int64(len(line)) {
		t.Fatal(st.Size(), err)
	}
	list, err := l.Recent(1 << 20)
	if err != nil || list[0].Event != "last" || len(list) != int(st.Size())/len(line)+1 {
		t.Error(len(list), err)
	}
}
