package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"

	"foxterm/internal/domain/session"
)

const (
	// maxWaitAny is how many sessions one call can wait for.
	maxWaitAny = 20
	// settle is how long waitAny goes on after the first session, for others that have finished as well.
	settle = 300 * time.Millisecond
)

func refineWaitAny(p map[string]*jsonschema.Schema, pattern string) {
	p["names"].Items.Pattern = pattern
	p["names"].MinItems, p["names"].MaxItems = jsonschema.Ptr(1), jsonschema.Ptr(maxWaitAny)
	p["names"].UniqueItems = true
	limit(p["timeout_seconds"], 1, 600, "120")
}

// waitAny waits for all sessions at the same time until one of them is done, and reports every one that is.
// wait returns the latest state once a session is done or time runs out. An error is only about its own
// session, unless there is nothing else to tell.
func waitAny[T any](ctx context.Context, names []string, wait func(context.Context, string) (T, error),
	status func(T) session.Status, report func(string, T) (string, error)) (string, error) {
	type result struct {
		at    int
		state T
		err   error
	}
	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, len(names)) // so that nobody blocks on it after the return
	for i, name := range names {
		go func() {
			state, err := wait(waiting, name)
			results <- result{i, state, err}
		}()
	}

	got := make([]*result, len(names))
	var settled <-chan time.Time
collect:
	for range names {
		select {
		case r := <-results:
			got[r.at] = &r
			if settled == nil && (r.err != nil || session.ForDone.Reached(status(r.state))) {
				settled = time.After(settle)
			}
		case <-settled:
			break collect
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	var done, goOn []string
	var failed []error
	var asked, differ bool
	for i, name := range names {
		r := got[i]
		switch {
		case r == nil:
			goOn = append(goOn, name)
			continue
		case r.err == nil && !session.ForDone.Reached(status(r.state)):
			goOn = append(goOn, fmt.Sprintf("%s (%s)", name, status(r.state)))
			asked = asked || status(r.state) == session.Confirm
			continue
		}
		text, err := "", r.err
		if err == nil {
			text, err = report(name, r.state)
		}
		if err != nil {
			failed = append(failed, err)
			differ = differ || err.Error() != failed[0].Error()
			text = fmt.Sprintf("session: %s\nerror: %s", name, err)
		}
		done = append(done, text)
	}
	switch {
	case len(failed) < len(names):
	case !differ: // such as that the app is not running
		return "", failed[0]
	default:
		return "", errors.New(strings.Join(done, "\n\n"))
	}
	if len(done) == 0 {
		done = append(done, "Time ran out, and none of the sessions is done.")
	}
	if len(goOn) > 0 {
		done = append(done, "not done yet: "+strings.Join(goOn, ", "))
	}
	if asked {
		done = append(done, "Where the status is confirm, the user has not confirmed sending yet. Ask them to do it in the FoxTerm window.")
	}
	return strings.Join(done, "\n\n"), nil
}
