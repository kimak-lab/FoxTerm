package testkit

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"foxterm/protocol/api"
	"foxterm/server/internal/httpapi"
	"foxterm/server/internal/login"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
	"foxterm/server/internal/testdb"
)

// Server is a whole one, with a database, a signer, and a provider of its own.
type Server struct {
	URL      string
	Provider *Provider
	Orgs     *orgs.Service
	Owner    string // the address of the database for its owner
	API      string // and for the API
	Socket   string // of the signer
	Keys     *signer.Keys
	// StopSigner ends the process with the keys.
	StopSigner func()
	// Relay connects computers over HTTPS. RelaySecret is what it shares with the API.
	Relay       *httptest.Server
	RelaySecret relay.Secret
}

func NewServer(t testing.TB) *Server {
	t.Helper()
	owner, address := testdb.New(t)
	if _, _, err := store.Migrate(t.Context(), owner, address); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	keys, err := signer.OpenKeys(t.TempDir(), "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "s") // the path of a socket cannot be long
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = signer.NewServer(keys, slog.New(slog.DiscardHandler)).Serve(ctx, socket)
	}()
	s := &Server{Provider: NewProvider(t), Owner: owner, API: address, Socket: socket, Keys: keys, StopSigner: func() { cancel(); <-done }}
	t.Cleanup(s.StopSigner)
	client := signer.NewClient(socket)
	for range 200 {
		if client.Health(t.Context()) == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var h http.Handler
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	s.URL = ts.URL
	log := slog.New(slog.NewTextHandler(t.Output(), nil))
	var there *relay.Relay
	s.RelaySecret = "0123456789abcdef0123456789abcdef"
	s.Relay = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { there.ServeHTTP(w, r) }))
	there = relay.New(relay.Options{URL: s.Relay.URL, Secret: s.RelaySecret, Ask: relay.Asker(s.URL, s.RelaySecret), Log: log})
	provider := login.NewProvider(s.Provider.Config(), s.URL)
	s.Orgs = orgs.New(db, client, s.URL, provider.Name(), orgs.Relay{URL: s.Relay.URL, Secret: s.RelaySecret, Monthly: 1e9})
	go s.Orgs.Run(ctx)
	pages, err := login.NewPages(provider, login.About{Server: s.URL, Release: "test", Source: "https://example.com"}, log)
	if err != nil {
		t.Fatal(err)
	}
	h = httpapi.New(httpapi.Options{URL: s.URL, Info: api.Server{Versions: []int{api.Version}, Release: "test", Source: "https://example.com", Provider: provider.Name(), Wiki: true, Boards: true},
		Relay: relay.Answer(s.RelaySecret, s.Orgs.CheckRelay, func(err error) { log.Error("relay", "error", err) }),
		Orgs:  s.Orgs, Pages: pages, Log: log, Ready: func(r *http.Request) error { return db.Ping(r.Context()) }})
	relayed := make(chan struct{})
	relaying, stop := context.WithCancel(context.Background())
	go func() { defer close(relayed); there.Run(relaying) }()
	t.Cleanup(func() { stop(); <-relayed; s.Relay.Close() })
	return s
}

// SignIn returns the app of somebody with a verified address.
func (s *Server) SignIn(t testing.TB, name string) *App {
	t.Helper()
	return s.SignInAs(t, Verified(name))
}

func (s *Server) SignInAs(t testing.TB, claims map[string]any) *App {
	t.Helper()
	s.Provider.Says(claims)
	a := NewApp(s.URL)
	if err := a.SignIn(t.Context()); err != nil {
		t.Fatal(err)
	}
	return a
}

// Known returns the app of somebody who is signed in already, as the Owner of an organization of their own.
func (s *Server) Known(t testing.TB, op *App, name string) *App {
	t.Helper()
	_, a := s.Org(t, op, "Of "+name, name)
	return a
}

// Refused fails the test unless the server does not let these sign in.
func (s *Server) Refused(t testing.TB, claims map[string]any) {
	t.Helper()
	s.Provider.Says(claims)
	var e *api.Error
	if err := NewApp(s.URL).SignIn(t.Context()); !errors.As(err, &e) || e.Code != api.CodeForbidden {
		t.Error("may sign in:", claims["name"], err)
	}
}

// Operator claims the server.
func (s *Server) Operator(t testing.TB) *App {
	t.Helper()
	code, err := s.Orgs.NewClaimCode(t.Context())
	if err != nil || code == "" {
		t.Fatal("no code", err)
	}
	op := s.SignIn(t, "op")
	if err := op.Do(t.Context(), "POST", api.PathOperator, api.ClaimRequest{Code: code}, nil); err != nil {
		t.Fatal(err)
	}
	return op
}

// Org makes an organization with its Owner.
func (s *Server) Org(t testing.TB, op *App, name, owner string) (id string, a *App) {
	t.Helper()
	var inv api.Invitation
	if err := op.Do(t.Context(), "POST", api.PathOperatorOrgs, api.NewOrganization{Name: name, Owner: owner + "@example.com"}, &inv); err != nil {
		t.Fatal(err)
	}
	return inv.Org, s.SignIn(t, owner) // who joins by that
}

// Join invites somebody, who signs in. It returns the ID of the member.
func (s *Server) Join(t testing.TB, owner *App, org, name string, role api.Role) (member string, a *App) {
	t.Helper()
	var inv api.Invitation
	if err := owner.Do(t.Context(), "POST", Path(api.PathInvitations, org), api.InviteRequest{Email: name + "@example.com", Role: role}, &inv); err != nil {
		t.Fatal(err)
	}
	a = s.SignIn(t, name)
	var me api.Me
	if err := a.Do(t.Context(), "GET", api.PathMe, nil, &me); err != nil {
		t.Fatal(err)
	}
	for _, o := range me.Organizations {
		if o.ID == org {
			return o.Member, a
		}
	}
	t.Fatal("not in the organization")
	return "", nil
}
