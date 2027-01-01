package wiki

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

const (
	maxLines    = 200
	maxFound    = 20
	maxPart     = 40_000 // bytes of a page in one answer
	maxProposal = 100    // edits
)

// Home is the wiki that agents in a project use.
type Home struct {
	wiki.Place
	Name string // of the organization
}

var (
	errNotReady  = errors.New("This computer has not received the wiki yet. Try again in a moment.")
	errOldServer = errors.New("The server of this organization is an older version without a wiki. Tell the user.")
	errNoServer  = errors.New("The server does not answer, so nothing can be saved in the wiki now. Tell the user, and try again later.")
	errOther     = errors.New("The user has not decided about your last change of the wiki yet. Ask them to do that in the FoxTerm window first. To hear what they decide, call wiki_write again with exactly what you sent then.")
	errRevision  = errors.New("Somebody has changed this page since you have read it. Read it again with wiki_read, and then propose your change for what it says now.")
	errNoPage    = errors.New("There is no page with this ID in this wiki. Use wiki_search to find it.")
)

// enter returns the wiki of an agent with its lock held.
func (s *Service) enter(a wiki.Agent) (*one, Home, wiki.State, error) {
	h, err := s.cfg.Home(a.Project)
	if err != nil {
		return nil, h, wiki.State{}, err
	}
	if err := s.cfg.Agents(h.Place); err != nil {
		return nil, h, wiki.State{}, err
	}
	s.mu.Lock()
	old, silent := s.old[h.Account], s.silent[h.Account]
	s.mu.Unlock()
	w, err := s.open(h.Account, h.Org)
	if err != nil {
		return nil, h, wiki.State{}, err
	}
	if w.copy.Checked.IsZero() {
		w.mu.Unlock()
		if old {
			return nil, h, wiki.State{}, errOldServer
		}
		return nil, h, wiki.State{}, errNotReady
	}
	return w, h, wiki.State{Organization: h.Name, Silent: silent, Checked: w.copy.Checked}, nil
}

// Find searches a wiki for an agent, or lists its pages if query is empty. below is a page, or empty for all of it.
func (s *Service) Find(a wiki.Agent, query, below string) (wiki.Found, error) {
	w, _, state, err := s.enter(a)
	if err != nil {
		return wiki.Found{}, err
	}
	defer w.mu.Unlock()
	if _, ok := w.copy.Pages[below]; !ok && below != "" {
		return wiki.Found{}, errNoPage
	}
	f := wiki.Found{State: state}
	if query == "" {
		f.Lines, f.All = wiki.Outline(w.copy.Pages, below, maxLines)
		return f, nil
	}
	f.All = len(w.copy.Pages)
	f.Hits = w.index.Search(w.copy.Pages, query, below, maxFound+1)
	if len(f.Hits) > maxFound {
		f.Hits, f.More = f.Hits[:maxFound], true
	}
	return f, nil
}

// Read returns a page for an agent, from a place in its text on.
func (s *Service) Read(a wiki.Agent, id string, from int) (wiki.Text, error) {
	w, _, state, err := s.enter(a)
	if err != nil {
		return wiki.Text{}, err
	}
	defer w.mu.Unlock()
	p, ok := w.copy.Pages[id]
	if !ok {
		return wiki.Text{}, errNoPage
	}
	if from < 0 || from > len(p.Body) {
		return wiki.Text{}, fmt.Errorf("The text of this page ends at %d.", len(p.Body))
	}
	t := wiki.Text{State: state, ID: p.ID, Title: p.Title, Above: wiki.Above(w.copy.Pages, id), Revision: p.Revision, Edited: p.Edited, Editor: p.Editor, Agent: p.Agent, From: from, Size: len(p.Body)}
	t.Text, t.Next = wiki.Part(p.Body, from, maxPart)
	return t, nil
}

// Write asks the user about a change, and waits for a while until they have decided. Nothing is saved before that, whatever the
// settings say. The same call again waits on, or returns what they have decided meanwhile.
func (s *Service) Write(ctx context.Context, a wiki.Agent, p wiki.Proposal) (wiki.Outcome, error) {
	same, err := json.Marshal(p)
	if err != nil {
		return wiki.Outcome{}, err
	}
	s.mu.Lock()
	last := s.questions[a.Key]
	s.mu.Unlock()
	if last != nil && last.same == string(same) {
		return s.wait(ctx, a, last)
	}
	if last != nil && !last.settled() {
		return wiki.Outcome{}, errOther
	}
	q, err := s.propose(a, p)
	if err != nil {
		return wiki.Outcome{}, err
	}
	q.same = string(same)
	s.mu.Lock()
	// Another call can have been faster.
	if now := s.questions[a.Key]; now != last && !now.settled() || s.ended {
		s.mu.Unlock()
		return wiki.Outcome{}, errOther
	}
	s.questions[a.Key] = q
	s.mu.Unlock()
	s.cfg.OnQuestion(q.ID, true)
	return s.wait(ctx, a, q)
}

// propose makes the question, with the text as it would be saved.
func (s *Service) propose(a wiki.Agent, p wiki.Proposal) (*question, error) {
	w, h, state, err := s.enter(a)
	if err != nil {
		return nil, err
	}
	defer w.mu.Unlock()
	if state.Silent {
		return nil, errNoServer
	}
	name := a.Name
	if !api.WikiAgent(name) {
		name = "agent"
	}
	q := &question{home: h, key: a.Key, process: a.Process, agent: name, tag: w.copy.Tag, page: p.Page, done: make(chan struct{})}
	q.Question = Question{ID: s.cfg.NewID(), Account: h.Account, Org: h.Org, Organization: h.Name, Session: a.Session, Bot: a.Bot, Agent: name, New: p.Page == "", Time: s.cfg.Now()}
	var ok bool
	if p.Page == "" {
		if p.Revision != 0 || len(p.Edits) > 0 || p.Body == nil {
			return nil, errors.New("A new page needs a title and a body, and no revision or edits. To change a page, give its ID as page.")
		}
		if q.title, ok = api.WikiTitle(p.Title); !ok {
			return nil, fmt.Errorf("A page needs a title with at most %d characters.", api.MaxWikiTitle)
		}
		if p.Parent != "" {
			above, ok := w.copy.Pages[p.Parent]
			if !ok {
				return nil, errNoPage
			}
			q.Above = append(wiki.Above(w.copy.Pages, p.Parent), above.Title)
		}
		if len(q.Above) >= api.MaxWikiDepth {
			return nil, fmt.Errorf("Pages can only be %d levels deep. Choose another parent.", api.MaxWikiDepth)
		}
		q.page, q.parent, q.body = q.ID, p.Parent, *p.Body
	} else {
		now, ok := w.copy.Pages[p.Page]
		switch {
		case !ok:
			return nil, errNoPage
		case p.Title != "" || p.Parent != "":
			return nil, errors.New("The title and the place of a page can only be changed by the user. Leave out title and parent.")
		case (p.Body == nil) == (len(p.Edits) == 0):
			return nil, errors.New("Give either body or edits.")
		case len(p.Edits) > maxProposal:
			return nil, fmt.Errorf("Give at most %d edits, or the whole body.", maxProposal)
		case p.Revision != now.Revision:
			return nil, errRevision
		}
		q.title, q.base, q.before = now.Title, now.Revision, now.Body
		q.Above = wiki.Above(w.copy.Pages, p.Page)
		if p.Body != nil {
			q.body = *p.Body
		} else if q.body, err = wiki.Apply(now.Body, p.Edits); err != nil {
			return nil, err
		}
	}
	if q.body, ok = api.WikiBody(q.body); !ok {
		return nil, fmt.Errorf("A page can only have text, and at most %d KB of it.", api.MaxWikiBody>>10)
	}
	if !q.New && q.body == q.before {
		return nil, errors.New("This is what the page says already.")
	}
	q.Title = q.title
	return q, nil
}

// wait returns the outcome once, and then forgets it.
func (s *Service) wait(ctx context.Context, a wiki.Agent, q *question) (wiki.Outcome, error) {
	t := time.NewTimer(s.cfg.AskWait)
	defer t.Stop()
	select {
	case <-q.done:
	case <-t.C:
		return wiki.Outcome{Organization: q.home.Name}, nil
	case <-ctx.Done():
		return wiki.Outcome{}, ctx.Err() // the question stays: the agent may only have been interrupted
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.questions[a.Key] == q {
		delete(s.questions, a.Key)
	}
	return q.outcome, q.err
}

// Leave is for an MCP server that ends.
func (s *Service) Leave(process string) {
	if process == "" {
		return
	}
	s.mu.Lock()
	gone := s.dropLocked(func(q *question) bool { return q.process == process }, errors.New("The agent is gone."))
	s.mu.Unlock()
	for _, id := range gone {
		s.cfg.OnQuestion(id, false)
	}
}

// save does what the user has agreed to. It leaves alone what they are writing themselves.
func (s *Service) save(ctx context.Context, q *question) (revision int64, err error) {
	h := q.home
	if q.New {
		in := api.NewWikiPages{Pages: []api.NewWikiPage{{ID: q.page, Parent: q.parent, Title: q.title, Body: q.body, Agent: q.agent}}}
		return 1, s.change(ctx, h.Account, h.Org, "POST", org.Path(api.PathWikiPages, h.Org), in, nil)
	}
	in := api.SaveWikiPage{Tag: q.tag, Base: q.base, Title: q.title, Body: q.body, Agent: q.agent}
	var out api.WikiSaved
	err = s.change(ctx, h.Account, h.Org, "PUT", org.Path(api.PathWikiPage, h.Org, q.page), in, &out)
	return cmp.Or(out.Revision, q.base), err
}
