package orgs

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

// What members do on this computer also goes to the log of their organization: who, with which device, in which project by its
// ID, and what, but never what was on a screen or typed. The whole of it is in the log of this computer.

const (
	// maxHappened is how many events wait for a server that does not answer. Older ones are only in the log here.
	maxHappened = 1000
	// maxOfMember is how many events of one member count in a day. The server takes only so many of a computer, and nobody
	// should use that up, so that what others do is missing.
	maxOfMember = 1000
	// fullFor is how long nothing is sent to a server that has taken all that it takes from this computer.
	fullFor = 10 * time.Minute
	// watchAgain is how long it is not told again that a device watches a project.
	watchAgain = 10 * time.Minute
	lastWords  = time.Second
)

// tellEvery is how often events are sent. It is shorter in tests.
var tellEvery = 3 * time.Second

type place struct{ account, org string }

// queue has what waits for one organization.
type queue struct {
	events []api.HostEvent
	later  time.Time
	// of counts the events of each member on day.
	of  map[string]int
	day string
	// watched is when a device was last told to watch a project, with a role.
	watched map[string]time.Time
}

// Happened puts an event in the queue, if it is one for the organization. It does not block.
func (s *Service) Happened(e access.Event) {
	if e.Guest == nil || !slices.Contains(api.HostEvents, e.Event) || e.Event == "guest-unwatch" {
		return // the end of watching only says that somebody has looked at another project
	}
	one := api.HostEvent{ID: rand.Text(), Time: e.Time.UTC(), Event: e.Event, Result: e.Result, Member: e.Guest.Member, Device: e.GuestDevice, Project: e.ProjectID, Role: string(e.Role)}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.happened == nil {
		s.happened = map[place]*queue{}
	}
	at := place{e.Guest.Account, e.Guest.Org}
	q := s.happened[at]
	if day := s.cfg.Now().Format(time.DateOnly); q == nil || q.day != day {
		if q == nil {
			q = &queue{}
			s.happened[at] = q
		}
		q.of, q.day, q.watched = map[string]int{}, day, map[string]time.Time{}
	}
	if e.Event == "guest-watch" && e.Result == "ok" {
		// Every terminal that is shown is one, again each time.
		what := strings.Join([]string{one.Device, one.Project, one.Role}, " ")
		if s.cfg.Now().Sub(q.watched[what]) < watchAgain {
			return
		}
		q.watched[what] = s.cfg.Now()
	}
	q.of[one.Member]++
	if q.of[one.Member] == maxOfMember {
		one.Result = "ok: what follows today is only in the log of that computer"
	} else if q.of[one.Member] > maxOfMember {
		return
	}
	if q.events = append(q.events, one); len(q.events) > maxHappened {
		q.drop()
	}
}

// drop forgets the oldest event of the member who has the most, so that nobody pushes out what others did.
func (q *queue) drop() {
	waiting, most := map[string]int{}, ""
	for _, e := range q.events {
		if waiting[e.Member]++; waiting[e.Member] > waiting[most] {
			most = e.Member
		}
	}
	i := slices.IndexFunc(q.events, func(e api.HostEvent) bool { return e.Member == most })
	q.events = slices.Delete(q.events, i, i+1)
}

func (s *Service) tellHappened(ctx context.Context, account string) {
	tick := time.NewTicker(tellEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			s.sendHappened(ctx, account)
		case <-ctx.Done():
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), lastWords)
			defer cancel()
			s.sendHappened(last, account)
			return
		}
	}
}

func (s *Service) sendHappened(ctx context.Context, account string) {
	s.mu.Lock()
	var places []place
	for at, q := range s.happened {
		if at.account == account && len(q.events) > 0 && s.cfg.Now().After(q.later) {
			places = append(places, at)
		}
	}
	s.mu.Unlock()
	for _, at := range places {
		for ctx.Err() == nil {
			s.mu.Lock()
			q := s.happened[at]
			list := slices.Clone(q.events)
			s.mu.Unlock()
			list = list[:min(len(list), api.MaxEvents)]
			if len(list) == 0 {
				break
			}
			err := s.call(ctx, account, "POST", org.Path(api.PathLog, at.org), list, nil)
			if err != nil && !slices.Contains([]api.Code{api.CodeInvalid, api.CodeForbidden, api.CodeNotFound}, code(err)) {
				if code(err) == api.CodeLimit {
					s.mu.Lock()
					q.later = s.cfg.Now().Add(fullFor)
					s.mu.Unlock()
				}
				break
			}
			// Sent, or the server will never take them. New ones can have come, and pushed out old ones.
			sent := map[string]bool{}
			for _, e := range list {
				sent[e.ID] = true
			}
			s.mu.Lock()
			q.events = slices.DeleteFunc(q.events, func(e api.HostEvent) bool { return sent[e.ID] })
			s.mu.Unlock()
		}
	}
}
