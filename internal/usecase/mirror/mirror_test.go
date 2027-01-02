package mirror

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type copied struct {
	mu                   sync.Mutex
	here, there          int
	gone                 bool
	fail, pulls, checked int
	meanwhile            func()
}

func (c *copied) Version() (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return fmt.Sprint(c.here), c.gone, nil
}

func (c *copied) Pull(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pulls++
	if c.fail > 0 {
		c.fail--
		return errors.New("no")
	}
	c.here = c.there
	if c.meanwhile != nil {
		c.meanwhile()
		c.meanwhile = nil
	}
	return nil
}

func (c *copied) Checked() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.checked++
}

// with looks at it while nothing else does.
func (c *copied) with(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn()
}

func TestFollow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := New(RetryAfter)
		defer f.Close()
		start := time.Now()
		c := &copied{there: 1, fail: 4}
		f.Follow(c, "1")
		time.Sleep(22 * time.Second)
		synctest.Wait()
		c.with(func() {
			if c.here != 0 {
				t.Error("it did not wait")
			}
		})
		time.Sleep(2 * time.Second) // 1 + 2 + 5 + 15
		synctest.Wait()
		c.with(func() {
			if c.here != 1 || c.pulls != 5 || c.checked != 1 {
				t.Error(c.here, c.pulls, c.checked, time.Since(start))
			}
		})
		// What is here already is not asked for.
		f.Follow(c, "1")
		synctest.Wait()
		c.with(func() {
			if c.pulls != 5 || c.checked != 2 {
				t.Error(c.pulls, c.checked)
			}
		})
		// More came while it was asking, and the server has more than it has said.
		c.with(func() {
			c.there = 3
			c.meanwhile = func() { c.there = 4; go f.Follow(c, "4") }
		})
		f.Follow(c, "2")
		time.Sleep(time.Minute)
		synctest.Wait()
		c.with(func() {
			if c.here != 4 || c.pulls > 8 {
				t.Error(c.here, c.pulls)
			}
		})
		// Nobody needs it anymore.
		before := 0
		c.with(func() { before, c.gone, c.there = c.pulls, true, 9 })
		f.Follow(c, "9")
		synctest.Wait()
		c.with(func() {
			if c.pulls != before {
				t.Error(c.pulls)
			}
		})
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.want) != 0 {
			t.Error("it still follows", f.want)
		}
	})
}

func TestState(t *testing.T) {
	f := New(RetryAfter)
	defer f.Close()
	no := errors.New("no")
	for i, c := range []struct {
		known, changed, old, silent bool
		err                         error
	}{{true, false, false, false, nil}, {false, true, true, false, nil}, {false, true, true, true, no}, {false, false, true, true, no}, {true, true, false, false, nil}} {
		changed := f.Heard("a", c.known, c.err)
		if old, silent := f.State("a"); changed != c.changed || old != c.old || silent != c.silent {
			t.Error(i, changed, old, silent)
		}
	}
}
