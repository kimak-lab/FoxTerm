package control

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/wiki"
	"foxterm/internal/usecase/sessions"
)

var errNoWiki = errors.New("This FoxTerm has no wiki.")

var errLostSession = errors.New("This session is not one of the FoxTerm that runs now, so it is not known which wiki belongs to it. Ask the user to reopen the session in FoxTerm.")

var errNoProject = errors.New("This chat works in no project, so it has no wiki. The user can start a chat that works in a project.")

// Caller is what an MCP server knows about itself. The app decides from it which wiki an agent gets: an agent in a session gets
// the one of its project, whatever its folder is.
type Caller struct {
	Pids []int `json:"pids,omitempty"` // see procenv.Ancestors
	// Child says that it runs in a session, as far as its environment tells.
	Child   bool   `json:"child,omitempty"`
	Folder  string `json:"folder,omitempty"`
	Process string `json:"process,omitempty"` // random
}

type wikiRequest struct {
	Caller Caller        `json:"caller,omitzero"`
	Client string        `json:"client,omitempty"` // what the MCP client calls itself
	Query  string        `json:"query,omitempty"`
	Page   string        `json:"page,omitempty"`
	From   int           `json:"from,omitempty"`
	Write  wiki.Proposal `json:"write,omitzero"`
}

type wikiResponse struct {
	Found   wiki.Found   `json:"found,omitzero"`
	Text    wiki.Text    `json:"text,omitzero"`
	Outcome wiki.Outcome `json:"outcome,omitzero"`
}

func serveWiki(handle func(string, func(context.Context, request, *response) error), m *sessions.Manager, bots bot.Agents, w wiki.Agents) {
	with := func(op string, fn func(context.Context, wiki.Agent, wikiRequest, *wikiResponse) error) {
		handle(op, func(ctx context.Context, in request, out *response) error {
			if w == nil {
				return errNoWiki
			}
			a, err := agentOf(m, bots, in.Wiki)
			if err != nil {
				return err
			}
			return fn(ctx, a, in.Wiki, &out.Wiki)
		})
	}
	with("wiki-search", func(_ context.Context, a wiki.Agent, in wikiRequest, out *wikiResponse) (err error) {
		out.Found, err = w.Find(a, strings.TrimSpace(in.Query), in.Page)
		return err
	})
	with("wiki-read", func(_ context.Context, a wiki.Agent, in wikiRequest, out *wikiResponse) (err error) {
		out.Text, err = w.Read(a, in.Page, in.From)
		return err
	})
	with("wiki-write", func(ctx context.Context, a wiki.Agent, in wikiRequest, out *wikiResponse) (err error) {
		out.Outcome, err = w.Write(ctx, a, in.Write)
		return err
	})
	handle("wiki-leave", func(_ context.Context, in request, _ *response) error {
		if w != nil {
			w.Leave(in.Wiki.Caller.Process)
		}
		return nil
	})
}

func agentOf(m *sessions.Manager, bots bot.Agents, in wikiRequest) (wiki.Agent, error) {
	c := in.Caller
	name := wiki.AgentName(in.Client)
	if i, ok := m.AgentOf(c.Pids); ok {
		return wiki.Agent{Name: cmp.Or(name, string(i.Kind)), Project: i.ProjectID, Session: i.Address(), Key: "session " + i.ID, Process: c.Process}, nil
	}
	if b, ok := bots.AgentOf(c.Pids); ok {
		if b.Project == nil {
			return wiki.Agent{}, errNoProject
		}
		return wiki.Agent{Name: cmp.Or(name, string(b.Kind)), Project: b.Project.ID, Bot: b.Name, Key: "bot " + b.Chat, Process: c.Process}, nil
	}
	if c.Child {
		return wiki.Agent{}, errLostSession
	}
	p, err := m.ProjectAt(c.Folder)
	if err != nil {
		return wiki.Agent{}, err
	}
	return wiki.Agent{Name: name, Project: p.ID, Key: "process " + c.Process, Process: c.Process}, nil
}

type clientKey struct{}

// WithClient says what the MCP client calls itself for which the calls with the returned context are.
func WithClient(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, clientKey{}, name)
}

// As makes the client say who calls, for the wiki. It asks for that each time, because a parent process can end.
func (c *Client) As(who func() Caller) *Client {
	c.who = who
	return c
}

func (c *Client) wiki(ctx context.Context, op string, in wikiRequest) (wikiResponse, error) {
	if c.who != nil {
		in.Caller = c.who()
	}
	in.Client, _ = ctx.Value(clientKey{}).(string)
	r, err := c.call(ctx, op, request{Wiki: in})
	return r.Wiki, err
}

// FindInWiki lists the pages if query is empty. page is the one to look below, or empty.
func (c *Client) FindInWiki(ctx context.Context, query, page string) (wiki.Found, error) {
	r, err := c.wiki(ctx, "wiki-search", wikiRequest{Query: query, Page: page})
	return r.Found, err
}

func (c *Client) ReadWiki(ctx context.Context, page string, from int) (wiki.Text, error) {
	r, err := c.wiki(ctx, "wiki-read", wikiRequest{Page: page, From: from})
	return r.Text, err
}

// WriteWiki asks the user, and waits for a while until they have decided.
func (c *Client) WriteWiki(ctx context.Context, p wiki.Proposal) (wiki.Outcome, error) {
	r, err := c.wiki(ctx, "wiki-write", wikiRequest{Write: p})
	return r.Outcome, err
}

// LeaveWiki takes back what this process has asked the user.
func (c *Client) LeaveWiki(ctx context.Context) error {
	_, err := c.wiki(ctx, "wiki-leave", wikiRequest{})
	return err
}
