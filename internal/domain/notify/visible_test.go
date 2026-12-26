package notify

import (
	"slices"
	"sync"
	"testing"
)

func TestVisible(t *testing.T) {
	var v Visible
	check := func(step string, seen ...string) {
		t.Helper()
		if got := v.IDs(); !slices.Equal(got, seen) {
			t.Errorf("%s: sees %q, want %q", step, got, seen)
		}
		for _, id := range []string{"a", "b", "pc:c"} {
			if got := v.Seen(id); got != slices.Contains(seen, id) {
				t.Errorf("%s: Seen(%q) = %t", step, id, got)
			}
		}
	}
	changed := func(step string, got, want bool) {
		t.Helper()
		if got != want {
			t.Errorf("%s: changed = %t, want %t", step, got, want)
		}
	}

	check("at first")
	changed("focus before a report", v.SetFocused(true), false)
	check("focused without a report")
	changed("first report", v.SetShown([]string{"pc:c", "a"}), true)
	check("report while focused", "a", "pc:c")
	changed("same terminals in another order", v.SetShown([]string{"a", "pc:c"}), false)
	changed("focus lost", v.SetFocused(false), true)
	check("not focused")
	changed("report without focus", v.SetShown([]string{"b"}), false)
	check("report without focus")
	changed("focus back", v.SetFocused(true), true)
	check("focus back", "b")
	changed("nothing shown", v.SetShown(nil), true)
	check("nothing shown")
}

func TestVisibleKeepsItsOwnList(t *testing.T) {
	var v Visible
	v.SetFocused(true)
	ids := []string{"b", "a"}
	v.SetShown(ids)
	if !slices.Equal(ids, []string{"b", "a"}) {
		t.Errorf("SetShown changed its argument: %q", ids)
	}
	ids[0] = "x"
	v.IDs()[0] = "x"
	if !v.Seen("a") || !v.Seen("b") {
		t.Errorf("sees %q, want a and b", v.IDs())
	}
}

func TestVisibleFromSeveralGoroutines(t *testing.T) {
	var v Visible
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 100 {
				v.SetShown([]string{"a"})
				v.SetFocused((i+j)%2 == 0)
				v.Seen("a")
				v.IDs()
			}
		})
	}
	wg.Wait()
}
