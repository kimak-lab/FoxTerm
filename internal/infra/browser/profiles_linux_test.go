package browser

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// After a crash, another program can have got the number that the lock names.
func TestLockOfAnotherProgram(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	lockAs(t, folderOf(p.folder, profile.ID), hostname(t), os.Getpid())
	wantInUse(t, p, profile.ID, false)
}

// A browser that has ended, but that nobody has waited for yet, does not count.
func TestEndedBrowser(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	browser := startHolder(t, folderOf(p.folder, profile.ID))
	wantInUse(t, p, profile.ID, true)
	if err := browser.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitForZombie(t, browser.Process.Pid)
	wantInUse(t, p, profile.ID, false)
}

func waitForZombie(t *testing.T, pid int) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(10 * time.Millisecond) {
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			t.Fatal(err)
		}
		// The state is after the name of the program, which is in parentheses.
		if _, state, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(state, "Z") {
			return
		}
	}
	t.Fatalf("process %d did not end", pid)
}
