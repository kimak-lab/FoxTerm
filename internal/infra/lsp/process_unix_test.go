//go:build !windows

package lsp

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"foxterm/internal/domain/lsp"
)

// What a server runs goes with it, also when the server does not stop by itself.
func TestNoProcessIsLeft(t *testing.T) {
	gone := func(t *testing.T, e *env) {
		t.Helper()
		for _, s := range e.starts() {
			if s.Child == 0 {
				t.Fatal("no child")
			}
			for _, pid := range []int{s.Pid, s.Child} {
				wait(t, "a process of the server is left", func() bool { return ended(pid) })
			}
		}
	}
	ways := map[string]struct {
		mode string
		end  func(t *testing.T, e *env, m *Manager)
	}{
		"close":   {"child", func(_ *testing.T, _ *env, m *Manager) { m.Close() }},
		"stop":    {"child", func(_ *testing.T, _ *env, m *Manager) { m.Stop("shop") }},
		"loading": {"child hang-init", func(_ *testing.T, _ *env, m *Manager) { m.Close() }},
		"deaf":    {"child ignore-shutdown", func(_ *testing.T, _ *env, m *Manager) { m.Close() }},
		"crash": {"child die-on-request", func(t *testing.T, e *env, m *Manager) {
			wait(t, "the failure", func() bool { return state(t, m, "shop", lsp.Go).State == lsp.Failed })
		}},
		"folder": {"child", func(_ *testing.T, e *env, m *Manager) {
			e.projects[0].Path = e.base
			m.Enforce()
		}},
		"turn off": {"child", func(_ *testing.T, _ *env, m *Manager) { _ = m.TurnOff("shop") }},
	}
	for name, way := range ways {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.goplsInstalled()
			e.project("shop", sources)
			m := e.manager()
			e.allow(m, "shop")
			e.set("mode", way.mode)
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, _ = m.Hover(t.Context(), "shop", "main.go", 1, 1)
			}()
			wait(t, "the start", func() bool { return len(e.starts()) == 1 })
			if !strings.Contains(way.mode, "hang-init") {
				<-done
			}
			way.end(t, e, m)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the question is still waiting")
			}
			gone(t, e)
		})
	}
}

// ended reports whether a process is gone, or only waits for its parent to take note.
func ended(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return true
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	return runtime.GOOS == "linux" && (err != nil || strings.Contains(string(stat), ") Z "))
}

func TestMemoryLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("memory is only known on Linux")
	}
	e := newEnv(t)
	e.goplsInstalled()
	e.project("shop", sources)
	m := e.manager()
	m.check, m.memory = 20*time.Millisecond, 1<<20
	e.allow(m, "shop")
	_, _ = m.Hover(t.Context(), "shop", "main.go", 1, 1)
	wait(t, "the server to be stopped", func() bool { return state(t, m, "shop", lsp.Go).State == lsp.Failed })
	if got := state(t, m, "shop", lsp.Go).Error; !strings.Contains(got, "memory") {
		t.Error(got)
	}
	m.Close()
	for _, s := range e.starts() {
		wait(t, "the server is left", func() bool { return ended(s.Pid) })
	}
}
