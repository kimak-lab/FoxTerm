package wiki

import (
	"context"
	"errors"
	"slices"
	"time"

	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

// Question is a change of a page that an agent waits for the user to agree to.
type Question struct {
	ID           string    `json:"id"`
	Account      string    `json:"account"`
	Org          string    `json:"org"`
	Organization string    `json:"organization"`
	Session      string    `json:"session"` // empty for an agent outside of FoxTerm
	Bot          string    `json:"bot"`     // empty for an agent that is none
	Agent        string    `json:"agent"`
	Title        string    `json:"title"`
	Above        []string  `json:"above"`
	New          bool      `json:"new"`
	Time         time.Time `json:"time"`
}

// Asked is a question with the text of the page before and after. After is exactly what would be saved.
type Asked struct {
	Question
	Before string `json:"before"`
	After  string `json:"after"`
}

type question struct {
	Question
	home         Home
	key, process string
	same         string // the proposal
	agent        string

	page, parent, title string
	tag                 string
	base                int64
	before, body        string

	busy bool // the user has agreed, and it is being saved
	// done is closed once outcome and err are set.
	done    chan struct{}
	outcome wiki.Outcome
	err     error
}

var (
	errAnswered = errors.New("This question is not open anymore. The agent may have been closed.")
	errChanged  = errors.New("Somebody has changed this page meanwhile, so nothing was saved. The agent has to read it again.")
)

func (q *question) settled() bool {
	if q == nil {
		return true
	}
	select {
	case <-q.done:
		return true
	default:
		return false
	}
}

// settleLocked lets the agent know, and lets go of the text.
func (q *question) settleLocked(o wiki.Outcome, err error) {
	if !q.settled() {
		o.Organization = q.home.Name
		q.outcome, q.err, q.before, q.body, q.busy = o, err, "", "", false
		close(q.done)
	}
}

// dropLocked forgets questions, and returns the IDs of those that the user still sees.
func (s *Service) dropLocked(which func(*question) bool, why error) (gone []string) {
	for key, q := range s.questions {
		if !which(q) {
			continue
		}
		if !q.settled() {
			gone = append(gone, q.ID)
		}
		q.settleLocked(wiki.Outcome{}, why)
		delete(s.questions, key)
	}
	return gone
}

// Questions returns what agents wait for, the oldest first.
func (s *Service) Questions() ([]Question, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Question{}
	for _, q := range s.questions {
		if !q.settled() {
			out = append(out, q.Question)
		}
	}
	slices.SortFunc(out, func(a, b Question) int { return a.Time.Compare(b.Time) })
	return out, nil
}

func (s *Service) questionLocked(id string) (*question, error) {
	for _, q := range s.questions {
		if q.ID == id && !q.settled() {
			return q, nil
		}
	}
	return nil, errAnswered
}

func (s *Service) Question(id string) (Asked, error) {
	if err := s.cfg.Refuse(); err != nil {
		return Asked{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	q, err := s.questionLocked(id)
	if err != nil {
		return Asked{}, err
	}
	return Asked{Question: q.Question, Before: q.before, After: q.body}, nil
}

// Answer saves the change if the user agrees. If that fails and can still work later, the question stays.
func (s *Service) Answer(ctx context.Context, id string, agree bool) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	s.mu.Lock()
	q, err := s.questionLocked(id)
	if err == nil && q.busy {
		err = errors.New("This is being saved already.")
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if !agree {
		q.settleLocked(wiki.Outcome{Declined: true}, nil)
		s.mu.Unlock()
		s.cfg.OnQuestion(id, false)
		return nil
	}
	q.busy = true
	copied := *q // settling it, such as when the agent ends, takes the text away
	s.mu.Unlock()

	var revision int64
	refused := s.cfg.Agents(q.home.Place)
	if err = refused; err == nil {
		revision, err = s.save(ctx, &copied)
	}
	told := err // to the agent
	switch code(err) {
	case api.CodeStale:
		err, told = errChanged, errRevision
	case api.CodeNotFound:
		err, told = errPage, errNoPage
	default:
		if err != nil && refused == nil {
			s.mu.Lock()
			q.busy = false
			s.mu.Unlock()
			return err
		}
	}
	o := wiki.Outcome{}
	if err == nil {
		o = wiki.Outcome{Saved: true, Page: q.page, Revision: revision}
	}
	s.mu.Lock()
	q.settleLocked(o, told)
	s.mu.Unlock()
	s.cfg.OnQuestion(id, false)
	return err
}
