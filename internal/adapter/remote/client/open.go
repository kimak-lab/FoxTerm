package client

import (
	"context"
	"time"

	"foxterm/internal/adapter/remote/wire"
)

// OpenTimeout limits one try of Open until the host has answered.
const OpenTimeout = 20 * time.Second

// Error is a connection that failed.
type Error struct {
	Message string
	// Permanent means that trying again later does not help. The user has to do something first.
	Permanent bool
	// Login means that ssh cannot log in without the user. "ssh address" in a terminal can.
	Login bool
}

func (e *Error) Error() string { return e.Message }

// ErrNoAnswer is what Open returns after OpenTimeout.
var ErrNoAnswer = &Error{Message: "The other computer did not answer in time."}

// ownConnection is the key of a context for a connection that must not share the TCP connection of
// ssh with another one, such as a ControlMaster of the user. Those for ports and for the screen are such
// ones, because typing would wait behind what goes through them. The value is the wire.Hello that says
// what the connection is for.
type ownConnection struct{}

// WithOwnConnection asks Open for a connection of its own, for what hello says.
func WithOwnConnection(ctx context.Context, hello wire.Hello) context.Context {
	return context.WithValue(ctx, ownConnection{}, hello)
}

// OwnConnection reports whether Open is asked for a connection of its own, see ownConnection.
func OwnConnection(ctx context.Context) bool { return ctx.Value(ownConnection{}) != nil }

// Shared lets Open share a connection after all.
func Shared(ctx context.Context) context.Context { return context.WithValue(ctx, ownConnection{}, nil) }
