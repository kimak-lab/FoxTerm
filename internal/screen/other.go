//go:build !linux

package screen

import "context"

// New returns a System that keeps what it needs in a folder. On this system, it can do nothing.
func New(string) System { return none{} }

type none struct{}

func (none) Status(context.Context) Status                     { return Status{Problem: ErrNotSupported.Error()} }
func (none) Open(context.Context, Kind, bool) (Capture, error) { return nil, ErrNotSupported }
func (none) SetUp(context.Context) (bool, error)               { return false, ErrNotSupported }
func (none) Forget() error                                     { return nil }
func (none) WatchLock(func(bool)) func()                       { return func() {} }
func (none) Lock() error                                       { return ErrNotSupported }
func (none) KeepAwake() (func(), error)                        { return nil, ErrNotSupported }
