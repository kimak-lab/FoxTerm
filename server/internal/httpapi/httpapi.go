// Package httpapi is what the app talks to, see foxterm/protocol/api.
package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/limit"
	"foxterm/server/internal/login"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/scim"
)

const maxBody = 64 << 10

// large are the requests that can have more, and how much, but only from somebody who is signed in: those with pages of a wiki,
// with chats, and with what people write in boards.
var large = map[string]int64{"POST " + api.PathWikiPages: api.MaxWikiRequest, "PUT " + api.PathWikiPage: api.MaxWikiRequest, "PUT " + api.PathBot: api.MaxWikiRequest, "POST " + api.PathBotChat: api.MaxWikiRequest,
	"POST " + api.PathBoardIssues: api.MaxIssueRequest, "PATCH " + api.PathIssue: api.MaxIssueRequest, "POST " + api.PathComments: api.MaxIssueRequest, "PUT " + api.PathComment: api.MaxIssueRequest,
	"POST " + api.PathBoardImages: api.MaxImageRequest}

// bodyTime is how long a request may take to arrive.
var bodyTime = 10 * time.Second

// largeTime is that for a large one.
const largeTime = 60 * time.Second

type Options struct {
	// URL is what this server is called from outside. Requests are checked against it.
	URL     string
	Proxies []netip.Prefix
	Info    api.Server
	Orgs    *orgs.Service
	Pages   *login.Pages
	Log     *slog.Logger
	// Relay answers the relay, or is nil if there is none.
	Relay http.Handler
	// Ready says whether the database answers.
	Ready func(*http.Request) error
}

type server struct {
	Options
	everyone  *limit.Limiter // by address. Many people can share one
	strangers *limit.Limiter // by address, for requests without a token
	devices   *limit.Limiter // by key, after it has signed in
	seen      *limit.Seen
	health    health
	certs     *limit.Limiter // for certificates, by device
	people    *limit.Limiter // and by person, who can have many devices
	companies *limit.Limiter // for the directory of a company, by organization
}

func New(o Options) http.Handler {
	s := &server{Options: o, everyone: limit.New(600, 50), strangers: limit.New(60, 2), devices: limit.New(120, 10), certs: limit.New(20, 1.0/60), people: limit.New(100, 5.0/60), companies: limit.New(200, 25), seen: limit.NewSeen(2*proof.Age + time.Minute)}
	return login.Protect(s.routes())
}

func (s *server) routes() http.Handler {
	pages := http.NewServeMux()
	s.Pages.Register(pages)

	open := http.NewServeMux()
	open.HandleFunc("GET "+api.PathServer, func(w http.ResponseWriter, r *http.Request) { answer(w, s.Info) })
	open.HandleFunc("POST "+api.PathToken, s.token)
	open.Handle("/", pages)

	in := http.NewServeMux()
	for pattern, h := range s.signedIn() {
		in.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			who, err := s.who(r)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			out, err := h(r, who)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			answer(w, out)
		})
	}

	directory := scim.New(scim.Options{URL: s.URL, Orgs: s.Orgs, Log: s.Log, BodyTime: bodyTime,
		Stranger: func(r *http.Request) bool { return s.strangers.Allow(limit.From(r, s.Proxies), time.Now()) },
		Known:    func(org string) bool { return s.companies.Allow(org, time.Now()) }})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" { // for the container
			if err := s.health.ask(func() error { return s.Ready(r) }); err != nil {
				http.Error(w, "the database does not answer", http.StatusServiceUnavailable)
			}
			return
		}
		if r.URL.Path == relay.PathCheck && s.Relay != nil {
			s.Relay.ServeHTTP(w, r)
			return
		}
		// Nobody holds a connection open by not sending the rest of a request.
		c := http.NewResponseController(w)
		_ = c.SetReadDeadline(time.Now().Add(bodyTime))
		if strings.HasPrefix(r.URL.Path, orgs.DirectoryPath) && s.everyone.Allow(limit.From(r, s.Proxies), time.Now()) {
			directory.ServeHTTP(w, r)
			return
		}
		now, address := time.Now(), limit.From(r, s.Proxies)
		_, pattern := in.Handler(r)
		if !s.everyone.Allow(address, now) || (pattern == "" || r.Header.Get("Authorization") == "") && !s.strangers.Allow(address, now) {
			s.fail(w, r, errLimit)
			return
		}
		most := int64(maxBody)
		if large[pattern] > 0 {
			// Anybody can make a proof, so the token counts. All of it is checked again below.
			if _, _, err := s.signedInAs(r); err != nil {
				s.fail(w, r, err)
				return
			}
			most = large[pattern]
			_ = c.SetReadDeadline(time.Now().Add(largeTime))
		}
		r.Body = http.MaxBytesReader(w, r.Body, most)
		// All of it is here before anybody looks who has sent it. Otherwise a device could begin a request, be revoked, and
		// then say what it wants.
		sent, err := io.ReadAll(r.Body)
		if err != nil {
			s.fail(w, r, &api.Error{Code: api.CodeInvalid, Message: "The request makes no sense."})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(sent))
		_ = c.SetReadDeadline(time.Time{}) // some answers take longer
		if pattern != "" {
			in.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			if _, pattern := open.Handler(r); pattern == "" || pattern == "/" {
				s.fail(w, r, &api.Error{Code: api.CodeNotFound, Message: "This server does not know this request. It may be older than your FoxTerm."})
				return
			}
		}
		open.ServeHTTP(w, r)
	})
}

// health remembers for a moment whether the database answers, because anybody can ask.
type health struct {
	mu  sync.Mutex
	at  time.Time
	err error
}

func (h *health) ask(fn func() error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if time.Since(h.at) > time.Second {
		h.err = fn()
		h.at = time.Now()
	}
	return h.err
}

type handler func(*http.Request, orgs.Who) (any, error)

// done is for what has no answer but that it worked.
func done(err error) (any, error) { return struct{}{}, err }

func body[T any](r *http.Request) (v T, err error) {
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
		return v, &api.Error{Code: api.CodeInvalid, Message: "The request makes no sense."}
	}
	return v, nil
}

// number reads a parameter, which is 0 if it is not there.
func number(r *http.Request, name string) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, &api.Error{Code: api.CodeInvalid, Message: "The request makes no sense."}
	}
	return n, nil
}

// revision reads the number in the address.
func revision(r *http.Request) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
	if err != nil || n <= 0 {
		return 0, &api.Error{Code: api.CodeNotFound, Message: "There is no such thing, or you may not see it."}
	}
	return n, nil
}

func value[T any](v T, err error) (any, error) { return v, err }

// signedIn has everything that needs somebody who is signed in. A test tries each with IDs of another organization.
func (s *server) signedIn() map[string]handler {
	o := s.Orgs
	return map[string]handler{
		"GET " + api.PathMe:    func(r *http.Request, w orgs.Who) (any, error) { return value(o.Me(r.Context(), w)) },
		"DELETE " + api.PathMe: func(r *http.Request, w orgs.Who) (any, error) { return done(o.RevokeDevice(r.Context(), w, w.Device)) },
		"DELETE " + api.PathDevice: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.RevokeDevice(r.Context(), w, r.PathValue("id")))
		},
		"POST " + api.PathOperator: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.ClaimRequest](r)
			if err != nil {
				return nil, err
			}
			return done(o.Claim(r.Context(), w, in.Code))
		},
		"GET " + api.PathOperatorOrgs: func(r *http.Request, w orgs.Who) (any, error) { return value(o.All(r.Context(), w)) },
		"POST " + api.PathOperatorOrgs: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewOrganization](r)
			if err != nil {
				return nil, err
			}
			return value(o.Create(r.Context(), w, in))
		},
		"POST " + api.PathOperatorOwner: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.InviteRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.Appoint(r.Context(), w, r.PathValue("org"), in.Email))
		},
		"POST " + api.PathOperatorConfirm: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Confirm(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathInvitation: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.InvitationRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.Look(r.Context(), w, in.Secret))
		},
		"POST " + api.PathAccept: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.InvitationRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.Accept(r.Context(), w, in.Secret))
		},
		"GET " + api.PathOrg: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Details(r.Context(), w, r.PathValue("org")))
		},
		"DELETE " + api.PathOrg: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Delete(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathReviewed: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Reviewed(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathInvitations: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.InviteRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.Invite(r.Context(), w, r.PathValue("org"), in))
		},
		"DELETE " + api.PathOneInvitation: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Cancel(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"POST " + api.PathApprove: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Approve(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"PATCH " + api.PathMember: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.ChangeMember](r)
			if err != nil {
				return nil, err
			}
			return done(o.SetRole(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in.Role))
		},
		"DELETE " + api.PathMember: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.Remove(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"GET " + api.PathMemberDevice: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Devices(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"POST " + api.PathCertificates: func(r *http.Request, w orgs.Who) (any, error) {
			// The signer has a limit for the whole organization, which one device or person must not use up.
			if now := time.Now(); !s.certs.Allow(w.Device, now) || !s.people.Allow(w.Person, now) {
				return nil, errLimit
			}
			return value(o.Certify(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathGroups: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.GroupRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.SaveGroup(r.Context(), w, r.PathValue("org"), "", in))
		},
		"PUT " + api.PathGroup: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.GroupRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.SaveGroup(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"DELETE " + api.PathGroup: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteGroup(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"GET " + api.PathDirectory: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Directory(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathDirectory: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.TurnOnDirectory(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathDirectoryToken: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.NewDirectoryToken(r.Context(), w, r.PathValue("org")))
		},
		"DELETE " + api.PathDirectory: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.TurnOffDirectory(r.Context(), w, r.PathValue("org")))
		},
		"GET " + api.PathPolicy: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Policy(r.Context(), w, r.PathValue("org")))
		},
		"PUT " + api.PathPolicy: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[orgs.NewPolicy](r)
			if err != nil {
				return nil, err
			}
			return done(o.SetPolicy(r.Context(), w, r.PathValue("org"), in))
		},
		"GET " + api.PathLog: func(r *http.Request, w orgs.Who) (any, error) {
			before, err := number(r, api.ParamBefore)
			if err != nil {
				return nil, err
			}
			limit, err := number(r, api.ParamLimit)
			if err != nil {
				return nil, err
			}
			return value(o.Log(r.Context(), w, r.PathValue("org"), before, int(min(limit, api.MaxLogPage))))
		},
		"POST " + api.PathLog: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[[]api.HostEvent](r)
			if err != nil {
				return nil, err
			}
			return done(o.Told(r.Context(), w, r.PathValue("org"), in))
		},
		"POST " + api.PathMissed: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[revocation.Signed](r)
			if err != nil {
				return nil, err
			}
			return done(o.Missed(r.Context(), w, r.PathValue("org"), in))
		},
		"PUT " + api.PathHost: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.HostReport](r)
			if err != nil {
				return nil, err
			}
			return done(o.Report(r.Context(), w, r.PathValue("org"), in))
		},
		"GET " + api.PathHosts: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Hosts(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathTicket: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.TicketRequest](r)
			if err != nil {
				return nil, err
			}
			return value(o.Ticket(r.Context(), w, r.PathValue("org"), in.Host))
		},
		"POST " + api.PathWatch: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.Versions](r)
			if err != nil {
				return nil, err
			}
			return value(o.Watch(r.Context(), w, in))
		},
		"GET " + api.PathWiki: func(r *http.Request, w orgs.Who) (any, error) {
			after, err := number(r, api.ParamAfter)
			if err != nil {
				return nil, err
			}
			return value(o.Wiki(r.Context(), w, r.PathValue("org"), after))
		},
		"POST " + api.PathWikiPages: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewWikiPages](r)
			if err != nil {
				return nil, err
			}
			return value(o.AddWikiPages(r.Context(), w, r.PathValue("org"), in))
		},
		"PUT " + api.PathWikiPage: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.SaveWikiPage](r)
			if err != nil {
				return nil, err
			}
			return value(o.SaveWikiPage(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"DELETE " + api.PathWikiPage: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteWikiPage(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"POST " + api.PathWikiMove: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.MoveWikiPage](r)
			if err != nil {
				return nil, err
			}
			return done(o.MoveWikiPage(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"POST " + api.PathWikiRestore: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.RestoreWikiPage(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"DELETE " + api.PathWikiForever: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.WipeWikiPage(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"GET " + api.PathWikiTrash: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.WikiTrash(r.Context(), w, r.PathValue("org")))
		},
		"GET " + api.PathWikiRevisions: func(r *http.Request, w orgs.Who) (any, error) {
			before, err := number(r, api.ParamBefore)
			if err != nil {
				return nil, err
			}
			return value(o.WikiRevisions(r.Context(), w, r.PathValue("org"), r.PathValue("id"), before))
		},
		"GET " + api.PathWikiRevision: func(r *http.Request, w orgs.Who) (any, error) {
			n, err := revision(r)
			if err != nil {
				return nil, err
			}
			return value(o.WikiRevision(r.Context(), w, r.PathValue("org"), r.PathValue("id"), n))
		},
		"DELETE " + api.PathWikiRevision: func(r *http.Request, w orgs.Who) (any, error) {
			n, err := revision(r)
			if err != nil {
				return nil, err
			}
			return done(o.WipeWikiRevision(r.Context(), w, r.PathValue("org"), r.PathValue("id"), n))
		},
		"POST " + api.PathWikiLog: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.WikiEvent](r)
			if err != nil {
				return nil, err
			}
			return done(o.ToldWiki(r.Context(), w, r.PathValue("org"), in))
		},
		"GET " + api.PathBoards: func(r *http.Request, w orgs.Who) (any, error) {
			n, err := number(r, api.ParamAfter)
			if err != nil {
				return nil, err
			}
			return value(o.Boards(r.Context(), w, r.PathValue("org"), n))
		},
		"POST " + api.PathBoards: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewBoard](r)
			if err != nil {
				return nil, err
			}
			return done(o.AddBoard(r.Context(), w, r.PathValue("org"), in))
		},
		"PUT " + api.PathBoard: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.SaveBoard](r)
			if err != nil {
				return nil, err
			}
			return done(o.SaveBoard(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"DELETE " + api.PathBoard: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.WipeBoard(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"POST " + api.PathBoardLabels: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.BoardLabel](r)
			if err != nil {
				return nil, err
			}
			return done(o.AddBoardLabel(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"POST " + api.PathBoardIssues: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewIssue](r)
			if err != nil {
				return nil, err
			}
			return value(o.AddIssue(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"POST " + api.PathBoardMove: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.MoveIssues](r)
			if err != nil {
				return nil, err
			}
			return done(o.MoveIssues(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"POST " + api.PathBoardImages: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewImage](r)
			if err != nil {
				return nil, err
			}
			return done(o.AddImage(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"GET " + api.PathBoardTrash: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.BoardTrash(r.Context(), w, r.PathValue("org")))
		},
		"POST " + api.PathBoardLog: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.BoardEvent](r)
			if err != nil {
				return nil, err
			}
			return done(o.ToldBoard(r.Context(), w, r.PathValue("org"), in))
		},
		"PATCH " + api.PathIssue: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.ChangeIssue](r)
			if err != nil {
				return nil, err
			}
			return value(o.ChangeIssue(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"DELETE " + api.PathIssue: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteIssue(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"POST " + api.PathIssueRestore: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.RestoreIssue(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"DELETE " + api.PathIssueForever: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.WipeIssue(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"GET " + api.PathIssueEvents: func(r *http.Request, w orgs.Who) (any, error) {
			n, err := number(r, api.ParamBefore)
			if err != nil {
				return nil, err
			}
			return value(o.IssueEvents(r.Context(), w, r.PathValue("org"), r.PathValue("id"), n))
		},
		"GET " + api.PathIssueEvent: func(r *http.Request, w orgs.Who) (any, error) {
			n, err := revision(r)
			if err != nil {
				return nil, err
			}
			return value(o.IssueEvent(r.Context(), w, r.PathValue("org"), r.PathValue("id"), n))
		},
		"POST " + api.PathComments: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.NewComment](r)
			if err != nil {
				return nil, err
			}
			return done(o.AddComment(r.Context(), w, r.PathValue("org"), r.PathValue("id"), in))
		},
		"PUT " + api.PathComment: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.SaveComment](r)
			if err != nil {
				return nil, err
			}
			return done(o.SaveComment(r.Context(), w, r.PathValue("org"), r.PathValue("id"), r.PathValue("comment"), in))
		},
		"DELETE " + api.PathComment: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteComment(r.Context(), w, r.PathValue("org"), r.PathValue("id"), r.PathValue("comment")))
		},
		"GET " + api.PathImage: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Image(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"DELETE " + api.PathImage: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.WipeImage(r.Context(), w, r.PathValue("org"), r.PathValue("id")))
		},
		"GET " + api.PathBots: func(r *http.Request, w orgs.Who) (any, error) {
			after, err := number(r, api.ParamAfter)
			if err != nil {
				return nil, err
			}
			return value(o.Bots(r.Context(), w, after))
		},
		"PUT " + api.PathBot: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.SaveBot](r)
			if err != nil {
				return nil, err
			}
			return done(o.SaveBot(r.Context(), w, r.PathValue("id"), in))
		},
		"DELETE " + api.PathBot: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteBot(r.Context(), w, r.PathValue("id")))
		},
		"POST " + api.PathBotChat: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.PushBotChat](r)
			if err != nil {
				return nil, err
			}
			return value(o.PushBotChat(r.Context(), w, r.PathValue("id"), in))
		},
		"DELETE " + api.PathBotChat: func(r *http.Request, w orgs.Who) (any, error) {
			return done(o.DeleteBotChat(r.Context(), w, r.PathValue("id")))
		},
		"POST " + api.PathBotTake: func(r *http.Request, w orgs.Who) (any, error) {
			in, err := body[api.TakeBotChat](r)
			if err != nil {
				return nil, err
			}
			return value(o.TakeBotChat(r.Context(), w, r.PathValue("id"), in))
		},
		"GET " + api.PathBotItems: func(r *http.Request, w orgs.Who) (any, error) {
			after, err := number(r, api.ParamAfter)
			if err != nil {
				return nil, err
			}
			return value(o.BotItems(r.Context(), w, r.PathValue("id"), after, r.URL.Query().Get(api.ParamAll) != ""))
		},
		"GET " + api.PathRevocations: func(r *http.Request, w orgs.Who) (any, error) {
			return value(o.Revocations(r.Context(), w, r.PathValue("org")))
		},
	}
}

var (
	errSignedOut = &api.Error{Code: api.CodeSignedOut, Message: "Sign in again."}
	errClock     = &api.Error{Code: api.CodeClock, Message: "The clock of this computer is wrong. Set it, and try again."}
	errLimit     = &api.Error{Code: api.CodeLimit, Message: "Too many requests. Wait a moment."}
)

// prove checks the proof of a request, without remembering it: anyone can make one with a key of their own.
func (s *server) prove(r *http.Request, token string) (proof.Proof, error) {
	if len(r.Header.Values(proof.Header)) != 1 {
		return proof.Proof{}, errSignedOut
	}
	p, err := proof.Check(r.Header.Get(proof.Header), r.Method, s.URL+r.URL.EscapedPath(), token, time.Now())
	if errors.Is(err, proof.ErrClock) {
		return p, errClock
	} else if err != nil {
		return p, errSignedOut
	}
	return p, nil
}

// signedInAs says who has made a request, or somebody else has made again. Use who for anything but a first look.
func (s *server) signedInAs(r *http.Request) (orgs.Who, proof.Proof, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), proof.Scheme+" ")
	if !ok || token == "" {
		return orgs.Who{}, proof.Proof{}, errSignedOut
	}
	p, err := s.prove(r, token)
	if err != nil {
		return orgs.Who{}, p, err
	}
	who, err := s.Orgs.Authenticate(r.Context(), token, proof.Thumbprint(p.Key))
	who.Key = string(p.Key)
	return who, p, err
}

func (s *server) who(r *http.Request) (orgs.Who, error) {
	who, p, err := s.signedInAs(r)
	if err != nil {
		return orgs.Who{}, err
	}
	if !s.devices.Allow(who.Device, time.Now()) {
		return orgs.Who{}, errLimit
	}
	if !s.seen.First(who.Device+p.ID, time.Now()) {
		return orgs.Who{}, errSignedOut
	}
	return who, nil
}

func (s *server) token(w http.ResponseWriter, r *http.Request) {
	in, err := body[api.TokenRequest](r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p, err := s.prove(r, "")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// The code works only once, so the proof does too.
	result, ok := s.Pages.Redeem(in.Code, in.Verifier, proof.Thumbprint(p.Key))
	if !ok {
		s.fail(w, r, &api.Error{Code: api.CodeForbidden, Message: "This sign-in is too old. Try again."})
		return
	}
	token, err := s.Orgs.SignIn(r.Context(), result)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	answer(w, api.Token{Token: token})
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

var status = map[api.Code]int{
	api.CodeInvalid: http.StatusBadRequest, api.CodeSignedOut: http.StatusUnauthorized, api.CodeClock: http.StatusUnauthorized,
	api.CodeForbidden: http.StatusForbidden, api.CodeNotFound: http.StatusNotFound, api.CodeLastOwner: http.StatusConflict,
	api.CodeConflict: http.StatusConflict, api.CodeReview: http.StatusConflict, api.CodeStale: http.StatusConflict,
	api.CodeMoved: http.StatusConflict, api.CodeBusy: http.StatusConflict, api.CodeSilent: http.StatusConflict, api.CodeFull: http.StatusConflict, api.CodeLimit: http.StatusTooManyRequests, api.CodeInternal: http.StatusInternalServerError,
}

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	e, ok := errors.AsType[*api.Error](err)
	if !ok {
		// Only the log says what went wrong: it can be about the server.
		if r.Context().Err() == nil {
			s.Log.Error("a request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		}
		e = &api.Error{Code: api.CodeInternal, Message: "The server has a problem. Whoever runs it finds more in its log."}
	}
	if e.Code == api.CodeLimit {
		w.Header().Set("Retry-After", "5")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status[e.Code])
	_ = json.NewEncoder(w).Encode(e)
}
