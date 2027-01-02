package orgs

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/store"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/orgserver"
	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

// server is enough of one to sign in to. It writes down all that it is sent.
type server struct {
	*httptest.Server
	mu       sync.Mutex
	name     string
	versions []int
	seen     strings.Builder
	requests int
	tokens   map[string]string // the thumbprint of the key by token
	codes    map[string]url.Values
	fail     func(r *http.Request) *api.Error
	// more answers what the others do not, without the lock.
	more func(r *http.Request, key string, body []byte) (any, *api.Error)
}

func newServer(t *testing.T, name string) *server {
	s := &server{name: name, versions: []int{1}, tokens: map[string]string{}, codes: map[string]url.Values{}}
	s.Server = httptest.NewTLSServer(s)
	t.Cleanup(s.Close)
	return s
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests++
	body, _ := io.ReadAll(r.Body)
	s.seen.WriteString(r.URL.String() + "\n" + string(body) + "\n")
	for k, v := range r.Header {
		s.seen.WriteString(k + strings.Join(v, " ") + "\n")
	}
	refuse := func(e *api.Error) { w.WriteHeader(400); _ = json.NewEncoder(w).Encode(e) }
	answer := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if s.fail != nil {
		if e := s.fail(r); e != nil {
			refuse(e)
			return
		}
	}
	switch r.URL.Path {
	case api.PathServer:
		answer(api.Server{Versions: s.versions, Release: "1"})
		return
	case api.PathSignIn:
		q := r.URL.Query()
		s.codes["CODE-"+s.name] = q
		http.Redirect(w, r, q.Get(api.ParamRedirect)+"?"+url.Values{api.ParamCode: {"CODE-" + s.name}, api.ParamState: {q.Get(api.ParamState)}}.Encode(), http.StatusFound)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), proof.Scheme+" ")
	p, err := proof.Check(r.Header.Get(proof.Header), r.Method, s.URL+r.URL.EscapedPath(), token, time.Now())
	if err != nil {
		refuse(&api.Error{Code: api.CodeSignedOut, Message: err.Error()})
		return
	}
	key := proof.Thumbprint(p.Key)
	if r.URL.Path == api.PathToken {
		var in api.TokenRequest
		_ = json.Unmarshal(body, &in)
		q := s.codes[in.Code]
		delete(s.codes, in.Code)
		if q == nil || q.Get(api.ParamChallenge) != proof.Hash(in.Verifier) || q.Get(api.ParamKey) != key {
			refuse(&api.Error{Code: api.CodeForbidden, Message: "no"})
			return
		}
		s.tokens["TOKEN-"+s.name+key] = key
		answer(api.Token{Token: "TOKEN-" + s.name + key})
		return
	}
	if s.tokens[token] != key || token == "" {
		refuse(&api.Error{Code: api.CodeSignedOut, Message: "Sign in again."})
		return
	}
	if more := s.more; more != nil {
		s.mu.Unlock()
		v, e := more(r, key, body)
		s.mu.Lock()
		if e != nil {
			refuse(e)
			return
		} else if v != nil {
			answer(v)
			return
		}
	}
	switch r.URL.Path {
	case api.PathMe:
		if r.Method == "DELETE" {
			delete(s.tokens, token)
		}
		answer(api.Me{Person: api.Person{ID: "1", Name: "Rani at " + s.name}})
	case api.PathInvitation:
		answer(api.InvitationInfo{Organization: "Acme", Role: api.Member})
	case api.PathAccept:
		answer(api.Accepted{Organization: "o"})
	default:
		answer(struct{}{})
	}
}

func (s *server) all() string { s.mu.Lock(); defer s.mu.Unlock(); return s.seen.String() }

type lab struct {
	*Service
	vault  hostkeys.Vault
	opened []string
	cfg    Config
}

func newLab(t *testing.T, servers ...*server) *lab {
	t.Helper()
	roots := x509.NewCertPool()
	browser := &http.Client{}
	for _, s := range servers {
		roots.AddCert(s.Certificate())
		browser = s.Client() // all have the same certificate
	}
	l := &lab{vault: hostkeys.Vault(filepath.Join(t.TempDir(), "remote"))}
	l.cfg = Config{
		Saved: l.vault.File("accounts.json"), Keys: l.vault, Server: orgserver.New(roots),
		Receive: func() (org.Receiver, error) { return orgserver.Receive(func(net.Conn) bool { return false }) },
		Open: func(address string) error {
			l.opened = append(l.opened, address)
			go func() {
				if res, err := browser.Get(address); err == nil {
					res.Body.Close()
				}
			}()
			return nil
		},
		Refuse: func() error { return nil }, Device: "PC", System: "linux", OnChange: func() {},
	}
	l.Service = New(l.cfg)
	return l
}

func (l *lab) keys(t *testing.T) int {
	found, err := filepath.Glob(filepath.Join(string(l.vault), "account-*.key"))
	if err != nil {
		t.Fatal(err)
	}
	return len(found)
}

func TestSignIn(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	// Looking at what is there does not talk to anyone.
	if list, err := l.Accounts(); err != nil || len(list) != 0 || s.requests != 0 {
		t.Fatal(list, err, s.requests)
	}
	id, err := l.SignIn(t.Context(), s.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.opened) != 1 || !strings.HasPrefix(l.opened[0], s.URL+"/login?") {
		t.Error(l.opened)
	}
	if v, err := l.Look(t.Context(), id); err != nil || v.Me.Person.Name != "Rani at a" || v.Server.Release != "1" {
		t.Error(v, err)
	}
	if _, err := l.SignIn(t.Context(), s.URL); err == nil {
		t.Error("signed in twice")
	}
	// It is still there after a restart, and the page does not get the token.
	again := New(l.cfg)
	list, err := again.Accounts()
	if err != nil || len(list) != 1 || list[0].ID != id || list[0].Person.Name != "Rani at a" || list[0].SignedOut {
		t.Fatal(list, err)
	}
	if body, _ := json.Marshal(list); strings.Contains(string(body), "TOKEN") {
		t.Errorf("%s", body)
	}
	if _, err := again.Look(t.Context(), id); err != nil {
		t.Error(err)
	}
	if err := again.SignOut(t.Context(), id, false); err != nil {
		t.Error(err)
	}
	if list, err := again.Accounts(); err != nil || len(list) != 0 || l.keys(t) != 0 || len(s.tokens) != 0 {
		t.Error(list, err, l.keys(t), s.tokens)
	}
	before := s.requests
	if _, err := again.Look(t.Context(), id); err == nil || s.requests != before {
		t.Error("the server is asked after signing out", err)
	}
}

// ORG-3 and ORG-58: the keys stay here, and servers learn nothing about each other.
func TestServersAreApart(t *testing.T) {
	a, b := newServer(t, "a"), newServer(t, "b")
	l := newLab(t, a, b)
	first, err := l.SignIn(t.Context(), a.URL)
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.SignIn(t.Context(), b.URL)
	if err != nil {
		t.Fatal(err)
	}
	link := a.URL + "/invite#SECRET"
	if s, err := l.LookAtInvitation(t.Context(), link); err != nil || s.Invited == nil || s.Invited.Account != first {
		t.Error(s, err)
	}
	if _, err := l.Accept(t.Context(), second, link); err == nil {
		t.Error("the invitation went to another server")
	}
	if got, err := l.Accept(t.Context(), first, link); err != nil || got.Organization != "o" {
		t.Error(got, err)
	}
	for _, id := range []string{first, second} {
		if _, err := l.Look(t.Context(), id); err != nil {
			t.Error(err)
		}
	}
	thumbs := map[string]string{}
	for _, id := range []string{first, second} {
		key, err := l.vault.AccountKey(id)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []*server{a, b} {
			for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.StdEncoding} {
				if strings.Contains(s.all(), enc.EncodeToString(key.Seed())) || strings.Contains(s.all(), enc.EncodeToString(key)) {
					t.Error("a private key was sent")
				}
			}
		}
		thumbs[id] = base64.RawURLEncoding.EncodeToString(key[32:])
	}
	for _, c := range []struct {
		s     *server
		other []string
	}{{a, []string{b.URL, "TOKEN-b", "at b", thumbs[second]}}, {b, []string{a.URL, "TOKEN-a", "at a", thumbs[first], "SECRET"}}} {
		for _, o := range c.other {
			if strings.Contains(c.s.all(), o) {
				t.Errorf("%s was sent %s", c.s.name, o)
			}
		}
	}
}

func TestSignInAgain(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	id, err := l.SignIn(t.Context(), s.URL)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	clear(s.tokens) // revoked from another computer
	s.mu.Unlock()
	if _, err := l.Look(t.Context(), id); code(err) != api.CodeSignedOut {
		t.Error(err)
	}
	if list, _ := l.Accounts(); len(list) != 1 || !list[0].SignedOut {
		t.Error(list)
	}
	if st, err := l.LookAtInvitation(t.Context(), s.URL+"/invite#S"); err != nil || st.Invited != nil || st.Address != s.URL {
		t.Error(st, err)
	}
	next, err := l.SignIn(t.Context(), s.URL)
	if err != nil || next == id {
		t.Fatal(next, err)
	}
	if list, _ := l.Accounts(); len(list) != 1 || list[0].ID != next || list[0].SignedOut || l.keys(t) != 1 {
		t.Error(list, l.keys(t))
	}
}

func TestSignInFails(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	check := func(what, want string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", what, err)
		}
		if list, _ := l.Accounts(); len(list) != 0 || l.keys(t) != 0 {
			t.Errorf("%s: something is left: %v, %d keys", what, list, l.keys(t))
		}
	}
	s.versions = []int{2}
	_, err := l.SignIn(t.Context(), s.URL)
	check("a newer server", "newer FoxTerm", err)
	s.versions = []int{1}
	if len(l.opened) != 0 {
		t.Error("the browser was opened")
	}
	s.fail = func(r *http.Request) *api.Error {
		if r.URL.Path == api.PathToken {
			return &api.Error{Code: api.CodeSignedOut, Message: "Sign in again."}
		}
		return nil
	}
	_, err = l.SignIn(t.Context(), s.URL)
	check("another address", "another address for itself", err)
	s.fail = nil
	ctx, cancel := context.WithCancel(t.Context())
	l.Service.cfg.Open = func(string) error { cancel(); return nil }
	_, err = l.SignIn(ctx, s.URL)
	check("cancelled", "canceled", err)
	l.Service.cfg.Open = func(string) error { return errors.New("no browser") }
	_, err = l.SignIn(t.Context(), s.URL)
	check("no browser", "no browser", err)
}

type brokenFile struct{ store.File }

func (brokenFile) Write([]byte) error { return errors.New("the disk is full") }

func TestAccountsFile(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	l.Service.cfg.Saved = brokenFile{l.cfg.Saved}
	if _, err := l.SignIn(t.Context(), s.URL); err == nil || l.keys(t) != 0 {
		t.Error("signed in without saving it", err)
	}
	path := filepath.Join(string(l.vault), "accounts.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if list, err := New(l.cfg).Accounts(); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Error("the broken file is still there")
	}
}

// Where organizations are refused, nothing at all happens, whatever the page calls.
func TestRefused(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	id, err := l.SignIn(t.Context(), s.URL)
	if err != nil {
		t.Fatal(err)
	}
	no := errors.New("not here")
	l.Service.cfg.Refuse = func() error { return no }
	before := s.requests
	v := reflect.ValueOf(l.Service)
	n := 0
	for i := range v.NumMethod() {
		m := v.Type().Method(i)
		if m.Name == "Lock" {
			continue // it says why, see TestLock
		}
		var args []reflect.Value
		strs := 0
		for j := 1; j < m.Type.NumIn(); j++ {
			switch in := m.Type.In(j); {
			case in == reflect.TypeFor[context.Context]():
				args = append(args, reflect.ValueOf(t.Context()))
			case in.Kind() == reflect.String:
				a := id
				if m.Name == "SignIn" {
					a = "https://other.example.com"
				} else if m.Name == "LookAtInvitation" || m.Name == "Accept" && strs == 1 {
					a = s.URL + "/invite#S"
				}
				strs++
				args = append(args, reflect.ValueOf(a).Convert(in))
			default:
				args = append(args, reflect.Zero(in))
			}
		}
		out := v.Method(i).Call(args)
		n++
		if len(out) == 0 {
			continue // it only must not send anything
		}
		if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, no) {
			t.Errorf("%s: %v", m.Name, err)
		}
	}
	if n < 20 || s.requests != before || len(l.opened) != 1 {
		t.Error(n, s.requests-before, l.opened)
	}
}
