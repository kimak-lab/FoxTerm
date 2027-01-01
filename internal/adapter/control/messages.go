package control

import (
	"context"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// serveMessages is for agents in sessions and bots. Who sends a message follows from the process that asks, and an agent cannot
// say it.
func serveMessages(handle func(string, func(context.Context, request, *response) error), m *sessions.Manager, bots bot.Agents) {
	handle("list-peers", func(_ context.Context, in request, out *response) error {
		if b, ok := bots.AgentOf(in.Caller.Pids); ok {
			peers, err := m.BotPeers(b.Sender())
			out.Peers = peers
			return err
		}
		i, ok := m.AgentOf(in.Caller.Pids)
		if !ok {
			return session.ErrNoMessages
		}
		peers, err := m.Peers(i.ID)
		if err != nil {
			return err
		}
		writers, err := m.BotsOf(i.ID)
		out.Peers = append(peers, writers...)
		return err
	})
	handle("send-message", func(ctx context.Context, in request, out *response) (err error) {
		if b, ok := bots.AgentOf(in.Caller.Pids); ok {
			out.Sent, err = m.SendFromBot(ctx, b.Sender(), in.Name, in.Text, bots.Allowed(b.Chat, in.Name, in.Text))
			return err
		}
		i, ok := m.AgentOf(in.Caller.Pids)
		switch {
		case !ok:
			return session.ErrNoMessages
		case bot.IsAddress(in.Name):
			chat := bots.ChatAt(in.Name)
			from, err := m.Answering(i.ID, session.BotSender{Chat: chat, Address: in.Name})
			if err != nil {
				return err
			}
			if err := bots.Hear(chat, from.Address(), in.Text); err != nil {
				return err
			}
			out.Sent = session.MessageDelivered
			return nil
		}
		out.Sent, err = m.SendMessage(ctx, i.ID, in.Name, in.Text)
		return err
	})
}

func (c *Client) caller() Caller {
	if c.who == nil {
		return Caller{}
	}
	return c.who()
}

// Peers lists the sessions and bots that this agent can send messages to.
func (c *Client) Peers(ctx context.Context) ([]session.Peer, error) {
	r, err := c.call(ctx, "list-peers", request{Caller: c.caller()})
	return r.Peers, err
}

// SendMessage does not wait for an answer.
func (c *Client) SendMessage(ctx context.Context, to, text string) (session.MessageState, error) {
	r, err := c.call(ctx, "send-message", request{Caller: c.caller(), StartOptions: session.StartOptions{Name: to}, Text: text})
	return r.Sent, err
}
