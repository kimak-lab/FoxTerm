package control

import (
	"context"

	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// serveMessages is for agents in sessions. Who sends a message follows from the process that asks, and an agent cannot say it.
func serveMessages(handle func(string, func(context.Context, request, *response) error), m *sessions.Manager) {
	sender := func(c Caller) (string, error) {
		if i, ok := m.AgentOf(c.Pids); ok {
			return i.ID, nil
		}
		return "", session.ErrNoMessages
	}
	handle("list-peers", func(_ context.Context, in request, out *response) error {
		id, err := sender(in.Caller)
		if err == nil {
			out.Peers, err = m.Peers(id)
		}
		return err
	})
	handle("send-message", func(ctx context.Context, in request, out *response) error {
		id, err := sender(in.Caller)
		if err == nil {
			out.Sent, err = m.SendMessage(ctx, id, in.Name, in.Text)
		}
		return err
	})
}

func (c *Client) caller() Caller {
	if c.who == nil {
		return Caller{}
	}
	return c.who()
}

// Peers lists the sessions that this agent can send messages to.
func (c *Client) Peers(ctx context.Context) ([]session.Peer, error) {
	r, err := c.call(ctx, "list-peers", request{Caller: c.caller()})
	return r.Peers, err
}

// SendMessage does not wait for an answer.
func (c *Client) SendMessage(ctx context.Context, to, text string) (session.MessageState, error) {
	r, err := c.call(ctx, "send-message", request{Caller: c.caller(), StartOptions: session.StartOptions{Name: to}, Text: text})
	return r.Sent, err
}
