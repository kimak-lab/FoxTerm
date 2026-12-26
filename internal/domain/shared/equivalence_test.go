package shared

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSameAsCodeMirror runs testdata/equivalence.mjs, which compares the authority with ChangeSet of the
// CodeMirror that the frontend has installed. It is skipped without Node.js or without the packages.
//
// Run it with many more random changes after an upgrade of @codemirror/state:
//
//	FOXTERM_DRAFT_RUNS=10000 go test -run TestSameAsCodeMirror -v ./internal/domain/shared
func TestSameAsCodeMirror(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("there is no Node.js")
	}
	modules, err := filepath.Abs(filepath.Join("..", "..", "..", "frontend", "node_modules"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state", "commands"} {
		if _, err := os.Stat(filepath.Join(modules, "@codemirror", name, "dist", "index.js")); err != nil {
			t.Skip("the packages of the frontend are not installed")
		}
	}
	runs, err := strconv.Atoi(os.Getenv("FOXTERM_DRAFT_RUNS"))
	if err != nil {
		runs = 100
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, filepath.Join("testdata", "equivalence.mjs"), modules, "run", strconv.Itoa(runs), "1")
	var problems strings.Builder
	cmd.Stderr = &problems
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	type request struct {
		Op      string            `json:"op"`
		Client  string            `json:"client"`
		Owner   string            `json:"owner"`
		Version int               `json:"version"`
		Changes []json.RawMessage `json:"changes"`
		Cursor  *struct {
			Anchor int `json:"anchor"`
			Head   int `json:"head"`
		} `json:"cursor"`
		Seen  string          `json:"seen"`
		Total json.RawMessage `json:"total"`
	}
	type update struct {
		Client  string          `json:"client"`
		Changes json.RawMessage `json:"changes"`
	}
	type cursor struct {
		Anchor int `json:"anchor"`
		Head   int `json:"head"`
	}
	type answer struct {
		Error   string            `json:"error,omitempty"`
		Client  string            `json:"client,omitempty"`
		Updates []update          `json:"updates"`
		Version int               `json:"version"`
		Text    *string           `json:"text,omitempty"`
		Taken   string            `json:"taken,omitempty"`
		Reset   bool              `json:"reset,omitempty"`
		Cursors map[string]cursor `json:"cursors,omitempty"`
	}
	lines := bufio.NewScanner(out)
	lines.Buffer(nil, 4<<20)
	answers := json.NewEncoder(in)
	var d *Draft
	since := func(a *answer, version int) {
		ups, ok := d.Since(version)
		a.Reset = !ok
		if !ok {
			text := d.Text()
			a.Text = &text
		}
		a.Updates = []update{}
		for _, u := range ups {
			a.Updates = append(a.Updates, update{u.Client, u.Changes})
		}
	}
	cursors := func(a *answer) {
		a.Cursors = map[string]cursor{}
		for id, c := range d.Cursors() {
			a.Cursors[id] = cursor{c.Anchor, c.Head}
		}
	}
	for lines.Scan() {
		var r request
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		var a answer
		var err error
		switch r.Op {
		case "done":
			t.Logf("%s", r.Total)
			_ = in.Close()
			if err := cmd.Wait(); err != nil {
				t.Fatal(err, problems.String())
			}
			return
		case "new":
			d = New()
		case "join":
			a.Client = d.Join(r.Owner, r.Client)
		case "push":
			before := d.Version()
			var c *Cursor
			if r.Cursor != nil {
				c = &Cursor{r.Cursor.Anchor, r.Cursor.Head}
			}
			if err = d.Push(r.Owner, r.Client, r.Version, r.Changes, c); err == nil {
				since(&a, before)
				cursors(&a)
			}
		case "since":
			since(&a, r.Version)
		case "take":
			before := d.Version()
			if a.Taken, err = d.Take(r.Version, r.Seen); err == nil {
				since(&a, before)
			}
		case "text":
			text := d.Text()
			a.Text = &text
			cursors(&a)
		default:
			t.Fatal("unknown request", r.Op)
		}
		if err != nil {
			a.Error = err.Error()
		}
		a.Version = d.Version()
		if err := answers.Encode(a); err != nil {
			t.Fatal(err, problems.String())
		}
	}
	t.Fatal("Node.js ended early: ", cmd.Wait(), "\n", problems.String())
}
