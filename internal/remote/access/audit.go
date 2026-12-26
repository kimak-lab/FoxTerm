package access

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
)

const (
	maxLogAge  = 90 * 24 * time.Hour
	maxLogSize = 50 << 20
	// A log that is too large is cut to this, so that not every new event has to cut it again.
	keptLogSize = maxLogSize * 9 / 10
	// pruneEvery is how often old events are removed while the app runs.
	pruneEvery = 24 * time.Hour
)

// Event is one line of the log. It has fields for who, where, and what, and none for what was typed or
// shown, so that this can never end up in the log.
type Event struct {
	Time time.Time `json:"time"`
	// Event says what happened, such as "connect".
	Event string `json:"event"`
	// Result is "ok", "refused", or more about what was done or why it did not work.
	Result string `json:"result"`
	// Person is "owner" until there are guests.
	Person   string `json:"person,omitempty"`
	Device   string `json:"device,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	Address  string `json:"address,omitempty"`
	Project  string `json:"project,omitempty"`
	Terminal string `json:"terminal,omitempty"`
	// Port is the number of a port that was turned on or off. What goes through it is not logged.
	Port int `json:"port,omitempty"`
	// Other is the other person in what happened between two, such as a move of control of a terminal.
	Other string `json:"other,omitempty"`
	// Writers has who has changed a shared draft since it was sent last, when it is sent.
	Writers []string `json:"writers,omitempty"`
	// Via is "agent" if an agent on the device did it, not its user.
	Via string `json:"via,omitempty"`
}

// Log is a file with one JSON object per line.
type Log struct {
	path string

	mu     sync.Mutex
	pruned time.Time
	size   int64
}

func openLog(path string) *Log { return &Log{path: path} }

// Add writes an event. If that fails, the app goes on: access does not depend on the log.
func (l *Log) Add(e Event) {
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

func (l *Log) addLocked(e Event) error {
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
		var e Event
		if json.Unmarshal(kept[:end], &e) == nil && now.Sub(e.Time) <= maxLogAge {
			break
		}
		kept = kept[end:]
	}
	if len(kept) < len(body) {
		if err := WriteFile(l.path, kept); err != nil {
			return err
		}
	}
	l.pruned, l.size = now, int64(len(kept))
	return nil
}

// Recent returns the last events, the newest first.
func (l *Log) Recent(limit int) ([]Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Open(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Event{}, nil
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
	out := []Event{}
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var e Event
		if json.Unmarshal(lines.Bytes(), &e) == nil && !e.Time.IsZero() {
			out = append(out, e)
		}
	}
	slices.Reverse(out)
	return out[:min(len(out), limit)], nil
}
