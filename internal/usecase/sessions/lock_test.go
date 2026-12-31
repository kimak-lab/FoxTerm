package sessions_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync/atomic"
	"testing"

	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// open are the methods that work while FoxTerm is locked. A new method of Manager belongs here only if nobody can use it
// to see or to change a terminal.
var open = map[string]string{
	"Locked": "says it", "CloseViewers": "is for locking",
	"Hook": "comes from the running programs", "HasAgent": "finds out who asks", "AgentOf": "finds out who asks",
	"Stop": "ends something", "StopShell": "ends something", "Remove": "ends something", "Shutdown": "ends everything", "Withdraw": "ends a question", "CancelMessages": "ends questions",
	"Disconnected": "takes something away", "Limit": "takes something away",
	"Configure": "is for the settings", "Changed": "only tells the app", "MustConfirm": "asks a policy", "SharedAsked": "is about a draft that cannot be sent",
	"Relocate": "needs HoldFolder first",
	// The app itself needs these all the time. What shows them to somebody has to ask Locked, such as package control.
	"Projects": "app", "List": "app", "AgentShells": "app", "Modes": "app", "Controls": "app", "Busy": "app", "Delegated": "app", "TerminalsIn": "app",
}

func TestLocked(t *testing.T) {
	var locked atomic.Bool
	errLocked := errors.New("locked")
	a := newApp(t, func(c *sessions.Config) {
		c.Locked = func() error {
			if locked.Load() {
				return errLocked
			}
			return nil
		}
	})
	i := a.open(session.Shell)
	a.ready(i)
	v, err := a.Watch(i.ID, sessions.WatchOptions{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	locked.Store(true)
	a.CloseViewers()
	for {
		if _, err := v.Next(t.Context()); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}

	all := reflect.TypeFor[*sessions.Manager]()
	for n := range all.NumMethod() {
		method := all.Method(n)
		if open[method.Name] != "" {
			continue
		}
		args := []reflect.Value{reflect.ValueOf(a.Manager)}
		for k := 1; k < method.Type.NumIn(); k++ {
			arg := reflect.Zero(method.Type.In(k))
			switch method.Type.In(k) {
			case reflect.TypeFor[context.Context]():
				arg = reflect.ValueOf(t.Context())
			case reflect.TypeFor[string]():
				arg = reflect.ValueOf(i.ID)
			}
			args = append(args, arg)
		}
		out := method.Func.Call(args)
		if len(out) == 0 || out[len(out)-1].Type() != reflect.TypeFor[error]() {
			t.Errorf("%s cannot say that FoxTerm is locked. Is it for the list above?", method.Name)
		} else if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, errLocked) {
			t.Errorf("%s: %v", method.Name, err)
		}
	}
	for name := range open {
		if _, ok := all.MethodByName(name); !ok {
			t.Errorf("there is no %s anymore", name)
		}
	}

	// The program has not noticed anything, and its screen is still there.
	locked.Store(false)
	a.enter(i, "echo still-here")
	if _, err := a.Watch(i.ID, sessions.WatchOptions{Local: true}); err != nil {
		t.Error(err)
	}
}
