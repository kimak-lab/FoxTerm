package hostkeys

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/access"
)

const (
	maxLogAge  = 90 * 24 * time.Hour
	maxLogSize = 50 << 20
	// A log that is too large is cut to this, so that not every new event has to cut it again.
	keptLogSize = maxLogSize * 9 / 10
	// pruneEvery is how often old events are removed while the app runs.
	pruneEvery = 24 * time.Hour
)

// Log is a file with one JSON object per line.
type Log struct {
	path string

	mu     sync.Mutex
	pruned time.Time
	size   int64
}

func openLog(path string) *Log { return &Log{path: path} }

// logs has one Log for each file, because two of them could remove what the other one writes.
var logs sync.Map

// Add writes an event. If that fails, the app goes on: access does not depend on the log.
func (l *Log) Add(e access.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Time = e.Time.UTC().Truncate(time.Millisecond)
	if err := l.addLocked(e); err != nil {
		log.Printf("cannot write the access log: %v", err)
	}
}

func (l *Log) addLocked(e access.Event) error {
	if time.Since(l.pruned) > pruneEvery || l.size > maxLogSize {
		if err := l.pruneLocked(time.Now()); err != nil {
			return err
		}
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	n, err := f.Write(append(line, '\n'))
	l.size += int64(n)
	return errors.Join(err, f.Close())
}

// pruneLocked removes events that are too old, and the oldest ones if there are too many.
func (l *Log) pruneLocked(now time.Time) error {
	body, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		l.pruned, l.size = now, 0
		return nil
	} else if err != nil {
		return err
	}
	kept := body
	if len(kept) > maxLogSize {
		kept = kept[len(kept)-keptLogSize:]
		// The first line is cut off.
		kept = kept[bytes.IndexByte(kept, '\n')+1:]
	}
	// The lines are in the order of time.
	for len(kept) > 0 {
		end := bytes.IndexByte(kept, '\n') + 1
		if end == 0 {
			end = len(kept)
		}
		var e access.Event
		if json.Unmarshal(kept[:end], &e) == nil && now.Sub(e.Time) <= maxLogAge {
			break
		}
		kept = kept[end:]
	}
	if len(kept) < len(body) {
		if err := writeFile(l.path, kept); err != nil {
			return err
		}
	}
	l.pruned, l.size = now, int64(len(kept))
	return nil
}

// Recent returns the last events, the newest first.
func (l *Log) Recent(limit int) ([]access.Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Open(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return []access.Event{}, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	// Lines are short, so the last ones are within this many bytes.
	if st, err := f.Stat(); err != nil {
		return nil, err
	} else if skip := st.Size() - int64(limit)<<10; skip > 0 {
		if _, err := f.Seek(skip, io.SeekStart); err != nil {
			return nil, err
		}
	}
	out := []access.Event{}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var e access.Event
		if json.Unmarshal(lines.Bytes(), &e) == nil && !e.Time.IsZero() {
			out = append(out, e)
		}
	}
	slices.Reverse(out)
	return out[:min(len(out), limit)], nil
}
