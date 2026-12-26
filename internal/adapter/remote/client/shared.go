package client

import (
	"errors"
	"slices"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/shared"
)

// The host is the authority of the shared drafts of its sessions. Here, what the app window sends is
// passed on, and what the host says is passed back. The changes stay the JSON that they are, see
// api.DraftPushArgs.

const (
	// draftEvery is the least time between two pushes to a host, which ends the connection of who sends
	// much more often.
	draftEvery = 100 * time.Millisecond
	// maxDraftCursors is more than a host keeps editors of a draft.
	maxDraftCursors = 128
)

var errNoDrafts = errors.New("FoxTerm on the other computer is too old for this.")

// drafting returns the connection, if the host knows about shared drafts.
func (c *Client) drafting() (*link, error) {
	l, err := c.online()
	if err != nil {
		return nil, err
	}
	if !slices.Contains(l.features, api.FeatureDrafts) {
		return nil, errNoDrafts
	}
	return l, nil
}

// OpenDraft opens the shared draft of a terminal of the host. Config.OnDraft is then told about changes,
// until CloseDraft or the end of the connection: after a new one, the draft has to be opened again.
func (c *Client) OpenDraft(a api.DraftOpenArgs) (api.DraftState, error) {
	var out api.DraftState
	if _, err := c.drafting(); err != nil {
		return out, err
	}
	a.Terminal = c.own(a.Terminal)
	if err := c.call(api.DraftOpen, a, &out); err != nil {
		return api.DraftState{}, err
	}
	return c.cleanDraft(out), nil
}

// PushDraft sends changes. It waits if the last ones were sent just now.
func (c *Client) PushDraft(a api.DraftPushArgs) error {
	// The host would end the connection.
	size := 0
	for _, change := range a.Changes {
		size += len(change)
	}
	if len(a.Changes) > shared.MaxPush || size > shared.MaxPushBytes {
		return errors.New("Too much to send at once.")
	}
	if _, err := c.drafting(); err != nil {
		return err
	}
	c.mu.Lock()
	wait := time.Until(c.nextDraft)
	c.nextDraft = time.Now().Add(max(wait, 0) + draftEvery)
	c.mu.Unlock()
	time.Sleep(wait)
	a.Terminal = c.own(a.Terminal)
	return c.call(api.DraftPush, a, nil)
}

// CloseDraft removes the cursor on the host, which then says nothing more about the draft.
func (c *Client) CloseDraft(terminal string) error {
	if _, err := c.drafting(); err != nil {
		return err
	}
	return c.call(api.DraftClose, api.OfTerminal{Terminal: c.own(terminal)}, nil)
}

var errNoDraftSend = errors.New("FoxTerm on the other computer is too old to send drafts.")

// draftSending returns an error unless the host knows how to send drafts.
func (c *Client) draftSending() error {
	l, err := c.online()
	if err != nil {
		return err
	}
	if !slices.Contains(l.features, api.FeatureDraftSend) {
		return errNoDraftSend
	}
	return nil
}

// SendDraft types a draft into its terminal on the host, and presses Enter, see api.DraftSendArgs.
func (c *Client) SendDraft(a api.DraftSendArgs) error {
	if err := c.draftSending(); err != nil {
		return err
	}
	a.Terminal = c.own(a.Terminal)
	return c.call(api.DraftSend, a, nil)
}

// AskDraft asks those who may send a draft of the host to do so.
func (c *Client) AskDraft(a api.DraftAskArgs) error {
	if err := c.draftSending(); err != nil {
		return err
	}
	a.Terminal = c.own(a.Terminal)
	return c.call(api.DraftAsk, a, nil)
}

// cleanDraft gives a draft the IDs that this computer uses, and makes the names safe to show. The text
// and the changes stay as they are, because all editors need the same: the window shows them as text.
func (c *Client) cleanDraft(d api.DraftState) api.DraftState {
	d.Terminal = c.prefix + access.CleanName(strings.TrimPrefix(d.Terminal, c.prefix))
	d.Cursors = d.Cursors[:min(len(d.Cursors), maxDraftCursors)]
	for i := range d.Cursors {
		p := &d.Cursors[i]
		p.Who, p.Person = access.CleanName(p.Who), cleanPerson(p.Person)
	}
	d.Asks = d.Asks[:min(len(d.Asks), maxDraftCursors)]
	for i := range d.Asks {
		q := &d.Asks[i]
		q.Who, q.Person = access.CleanName(q.Who), cleanPerson(q.Person)
	}
	return d
}

func (c *Client) draftChanged(d api.DraftState) {
	if c.cfg.OnDraft != nil {
		c.cfg.OnDraft(c.cleanDraft(d))
	}
}
