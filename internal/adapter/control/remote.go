package control

import (
	"context"
	"time"

	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
)

// Operations on sessions on other computers. There are none for the connection to those computers, for
// what agents may use there, or for answering a question.

type remoteRequest struct {
	// Computer and Start are for remote-start, and Name for all operations on a session.
	Computer string          `json:"computer,omitempty"`
	Start    delegate.Start  `json:"start,omitzero"`
	Name     string          `json:"name,omitempty"`
	Replace  bool            `json:"replace,omitempty"`
	Until    session.WaitFor `json:"until,omitempty"`
}

type remoteResponse struct {
	Computers []delegate.Computer `json:"computers,omitempty"`
	Session   delegate.Session    `json:"session,omitzero"`
	Draft     delegate.Draft      `json:"draft,omitzero"`
	View      *delegate.View      `json:"view,omitempty"`
}

func serveRemote(handle func(string, func(context.Context, request, *response) error), remote delegate.Computers) {
	at := func(op string, fn func(context.Context, delegate.Address, request, *remoteResponse) error) {
		handle(op, func(ctx context.Context, in request, out *response) error {
			address, err := delegate.ParseAddress(in.Remote.Name)
			if err != nil {
				return err
			}
			return fn(ctx, address, in, &out.Remote)
		})
	}
	handle("remote-list", func(ctx context.Context, _ request, out *response) (err error) {
		out.Remote.Computers, err = remote.List(ctx)
		return err
	})
	handle("remote-start", func(ctx context.Context, in request, out *response) (err error) {
		out.Remote.Session, err = remote.Start(ctx, in.Remote.Computer, in.Remote.Start)
		return err
	})
	at("remote-draft", func(ctx context.Context, a delegate.Address, in request, out *remoteResponse) (err error) {
		out.Draft, err = remote.Write(ctx, a, in.Text, in.Remote.Replace)
		return err
	})
	at("remote-submit", func(ctx context.Context, a delegate.Address, _ request, out *remoteResponse) (err error) {
		out.Session, err = remote.Submit(ctx, a)
		return err
	})
	at("remote-wait", func(ctx context.Context, a delegate.Address, in request, out *remoteResponse) error {
		v, err := remote.Wait(ctx, a, in.Remote.Until, in.Timeout)
		out.View = &v
		return err
	})
	at("remote-read", func(ctx context.Context, a delegate.Address, in request, out *remoteResponse) error {
		v, err := remote.Read(ctx, a, in.History)
		out.View = &v
		return err
	})
	at("remote-stop", func(ctx context.Context, a delegate.Address, _ request, _ *remoteResponse) error {
		return remote.Stop(ctx, a)
	})
}

// Remote asks the running app about sessions on other computers.
type Remote struct{ c *Client }

var _ delegate.Computers = Remote{}

func (c *Client) Remote() Remote { return Remote{c} }

func (r Remote) call(ctx context.Context, op string, in request) (remoteResponse, error) {
	out, err := r.c.call(ctx, op, in)
	return out.Remote, err
}

func remoteAt(a delegate.Address) request {
	return request{Remote: remoteRequest{Name: a.String()}}
}

func (r Remote) List(ctx context.Context) ([]delegate.Computer, error) {
	out, err := r.call(ctx, "remote-list", request{})
	return out.Computers, err
}

func (r Remote) Start(ctx context.Context, computer string, s delegate.Start) (delegate.Session, error) {
	out, err := r.call(ctx, "remote-start", request{Remote: remoteRequest{Computer: computer, Start: s}})
	return out.Session, err
}

func (r Remote) Write(ctx context.Context, a delegate.Address, text string, replace bool) (delegate.Draft, error) {
	in := remoteAt(a)
	in.Text, in.Remote.Replace = text, replace
	out, err := r.call(ctx, "remote-draft", in)
	return out.Draft, err
}

func (r Remote) Submit(ctx context.Context, a delegate.Address) (delegate.Session, error) {
	out, err := r.call(ctx, "remote-submit", remoteAt(a))
	return out.Session, err
}

func (r Remote) view(ctx context.Context, op string, in request) (delegate.View, error) {
	out, err := r.call(ctx, op, in)
	if err != nil || out.View == nil {
		return delegate.View{}, err
	}
	return *out.View, nil
}

func (r Remote) Wait(ctx context.Context, a delegate.Address, until session.WaitFor, timeout time.Duration) (delegate.View, error) {
	in := remoteAt(a)
	in.Remote.Until, in.Timeout = until, timeout
	return r.view(ctx, "remote-wait", in)
}

func (r Remote) Read(ctx context.Context, a delegate.Address, history int) (delegate.View, error) {
	in := remoteAt(a)
	in.History = history
	return r.view(ctx, "remote-read", in)
}

func (r Remote) Stop(ctx context.Context, a delegate.Address) error {
	_, err := r.call(ctx, "remote-stop", remoteAt(a))
	return err
}
