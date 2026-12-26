//go:build !linux

// Package screen captures the screen of this computer. So far only Linux can do this.
package screen

import (
	"context"

	"foxterm/internal/domain/screen"
)

// New returns a System that keeps what it needs in a folder. On this system, it can do nothing.
func New(string) screen.System { return none{} }

type none struct{}

func (none) Status(context.Context) screen.Status {
	return screen.Status{Problem: screen.ErrNotSupported.Error()}
}
func (none) Open(context.Context, screen.Kind, bool) (screen.Capture, error) {
	return nil, screen.ErrNotSupported
}
func (none) SetUp(context.Context) (bool, error) { return false, screen.ErrNotSupported }
func (none) Forget() error                       { return nil }
func (none) WatchLock(func(bool)) func()         { return func() {} }
func (none) Lock() error                         { return screen.ErrNotSupported }
func (none) KeepAwake() (func(), error)          { return nil, screen.ErrNotSupported }
