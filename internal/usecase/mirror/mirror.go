// Package mirror brings copies on this computer up to what the server has, after the server has said that there is more. What
// is in a copy, and how it gets here, is up to whoever has it.
package mirror

import (
	"context"
	"sync"
	"time"
)

// RetryAfter is the time between attempts to get what is new. The last one repeats.
var RetryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// Copy is what one organization has of something. It has to be comparable, such as a pointer.
type Copy interface {
	// Version is the one of what is here, as in api.Versions. Gone says that nobody needs this copy anymore.
	Version() (version string, gone bool, err error)
	// Pull gets everything that is new.
	Pull(context.Context) error
	// Checked hears that the server has nothing newer.
	Checked()
}

type Follower struct {
	retry   []time.Duration
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	mu    sync.Mutex
	ended bool
	want  map[Copy]string // of those that are under way
	// silent has the accounts whose server has not answered, and old those whose server does not know what this is about.
	silent, old map[string]bool
}

func New(retry []time.Duration) *Follower {
	f := &Follower{retry: retry, want: map[Copy]string{}, silent: map[string]bool{}, old: map[string]bool{}}
	f.ctx, f.stop = context.WithCancel(context.Background())
	return f
}

// Close ends what is under way.
func (f *Follower) Close() {
	f.mu.Lock()
	f.ended = true
	f.mu.Unlock()
	f.stop()
	f.running.Wait()
}

// Heard takes note of an answer, or of none. Known says that the server knows what this is about. It returns if State is
// another one now.
func (f *Follower) Heard(account string, known bool, err error) (changed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	silent, old := err != nil, err == nil && !known
	changed = f.silent[account] != silent || err == nil && f.old[account] != old
	f.silent[account] = silent
	if err == nil {
		f.old[account] = old
	}
	return changed
}

// State says if the server of an account is too old for this, and if it does not answer.
func (f *Follower) State(account string) (old, silent bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.old[account], f.silent[account]
}

// Follow gets what is new on its own, and tries again until it has that.
func (f *Follower) Follow(c Copy, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, looping := f.want[c]
	if f.ended {
		return
	}
	f.want[c] = version
	if looping {
		return
	}
	f.running.Go(func() {
		for attempt := 0; ; attempt++ {
			done, err := f.catchUp(c)
			if done {
				return
			}
			if err == nil {
				attempt = -1
				continue
			}
			select {
			case <-time.After(f.retry[min(attempt, len(f.retry)-1)]):
			case <-f.ctx.Done():
			}
		}
	})
}

// catchUp is done once the copy is as new as the server has said, and then nobody follows anymore.
func (f *Follower) catchUp(c Copy) (done bool, err error) {
	version, gone, err := c.Version()
	f.mu.Lock()
	want := f.want[c]
	same := err == nil && version == want
	if done = gone || same || f.ctx.Err() != nil; done {
		delete(f.want, c)
	}
	f.mu.Unlock()
	if done {
		if same && !gone {
			c.Checked()
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := c.Pull(f.ctx); err != nil {
		return false, err
	}
	// The server can have said less than it has by now. What it has sent counts, so do not ask for ever.
	version, _, err = c.Version()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil && f.want[c] == want {
		f.want[c] = version
	}
	return false, nil
}
