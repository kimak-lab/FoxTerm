package login

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

const (
	// attemptTime is how long somebody has to sign in at the provider.
	attemptTime = 10 * time.Minute
	codeTime    = time.Minute
	maxText     = 128
)

// attempt is one sign-in. The browser keeps it, encrypted, so that many of them do not fill the memory of the server.
type attempt struct {
	// What the app has sent.
	Challenge, Key, Redirect, State, Device, System string
	// What the provider has to send back.
	ProviderState, Nonce, Verifier string
	// Form is set once the provider has said who this is. Only the page with the question knows it.
	Form  string
	Who   Person
	Until time.Time
}

// Result is a sign-in that the user has agreed to.
type Result struct {
	Who            Person
	Key            string // the thumbprint of the key of the device
	Device, System string
}

type code struct {
	Result
	challenge string
	until     time.Time
}

// Pages are what the browser of the user sees.
type Pages struct {
	provider Provider
	server   string
	about    About
	log      *slog.Logger
	aead     cipher.AEAD
	secure   bool

	mu    sync.Mutex
	codes map[string]code // by the hash of the code
}

// About is at the bottom of each page.
type About struct{ Server, Release, Source string }

func NewPages(p Provider, about About, log *slog.Logger) (*Pages, error) {
	key := make([]byte, 32) // a new one with each start: whoever is signing in then has to start again
	_, _ = rand.Read(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Pages{provider: p, server: about.Server, about: about, log: log, aead: aead, secure: strings.HasPrefix(about.Server, "https:"), codes: map[string]code{}}, nil
}

func (p *Pages) Register(m *http.ServeMux) {
	m.HandleFunc("GET "+api.PathSignIn, p.start)
	m.HandleFunc("GET "+CallbackPath, p.callback)
	m.HandleFunc("POST /approve", p.approve)
	m.HandleFunc("GET "+api.PathInvite, func(w http.ResponseWriter, r *http.Request) { p.show(w, http.StatusOK, "invite", nil) })
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { p.show(w, http.StatusOK, "home", nil) })
}

// The browser only sends a cookie with this name back if it came over HTTPS from this very server.
func (p *Pages) cookie() string {
	if p.secure {
		return "__Host-foxterm-login"
	}
	return "foxterm-login"
}

func (p *Pages) keep(w http.ResponseWriter, a attempt) {
	body, _ := json.Marshal(a)
	http.SetCookie(w, &http.Cookie{Name: p.cookie(), Value: base64.RawURLEncoding.EncodeToString(p.aead.Seal(nil, nil, body, nil)), Path: "/",
		Secure: p.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: int(attemptTime.Seconds())})
}

func (p *Pages) forget(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: p.cookie(), Path: "/", Secure: p.secure, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

func (p *Pages) kept(r *http.Request) (a attempt, ok bool) {
	c, err := r.Cookie(p.cookie())
	if err != nil {
		return a, false
	}
	box, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		return a, false
	}
	body, err := p.aead.Open(nil, nil, box, nil)
	return a, err == nil && json.Unmarshal(body, &a) == nil && time.Now().Before(a.Until)
}

// loopback is the only place that gets a code: a program on the computer of the browser.
func loopback(redirect string) bool {
	u, err := url.Parse(redirect)
	if err != nil || u.Scheme != "http" || u.Path != api.RedirectPath || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false
	}
	host, port, err := net.SplitHostPort(u.Host)
	return err == nil && host == "127.0.0.1" && port != ""
}

func (p *Pages) start(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	a := attempt{Challenge: q.Get(api.ParamChallenge), Key: q.Get(api.ParamKey), Redirect: q.Get(api.ParamRedirect), State: q.Get(api.ParamState),
		Device: Line(q.Get(api.ParamDevice)), System: q.Get(api.ParamSystem),
		ProviderState: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Until: time.Now().Add(attemptTime)}
	const hash = 43 // of SHA-256 in base64
	if len(a.Challenge) != hash || len(a.Key) != hash || !loopback(a.Redirect) || a.State == "" || len(a.State) > maxText || a.Device == "" ||
		a.System != "linux" && a.System != "windows" && a.System != "darwin" {
		p.show(w, http.StatusBadRequest, "problem", "This is not a sign-in of FoxTerm. Choose Sign in, in FoxTerm.")
		return
	}
	to, err := p.provider.Start(r.Context(), a.ProviderState, a.Nonce, a.Verifier)
	if err != nil {
		p.log.Error("the login provider does not answer", "provider", p.provider.Name(), "error", err)
		p.show(w, http.StatusBadGateway, "problem", "The login provider of this server does not answer. Try again later, or tell whoever runs this server.")
		return
	}
	p.keep(w, a)
	http.Redirect(w, r, to, http.StatusFound)
}

const again = "This sign-in is too old, or was started in another browser. Choose Sign in again, in FoxTerm."

func (p *Pages) callback(w http.ResponseWriter, r *http.Request) {
	a, ok := p.kept(r)
	q := r.URL.Query()
	if !ok || !same(a.ProviderState, q.Get("state")) {
		p.show(w, http.StatusBadRequest, "problem", again)
		return
	}
	a.ProviderState = "" // once
	if q.Get("code") == "" {
		p.forget(w)
		p.show(w, http.StatusForbidden, "problem", "You did not sign in. To try again, choose Sign in, in FoxTerm.")
		return
	}
	who, err := p.provider.Finish(r.Context(), q.Get("code"), a.Nonce, a.Verifier)
	if err != nil {
		p.log.Error("the login provider did not confirm a sign-in", "provider", p.provider.Name(), "error", err)
		p.forget(w)
		p.show(w, http.StatusForbidden, "problem", "The login provider did not confirm who you are. Choose Sign in again, in FoxTerm.")
		return
	}
	who.Name, who.Email = Line(who.Name), Line(who.Email)
	if who.Name == "" {
		who.Name = who.Email
	}
	a.Who, a.Form = who, rand.Text()
	p.keep(w, a)
	p.show(w, http.StatusOK, "question", a)
}

func (p *Pages) approve(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	a, ok := p.kept(r)
	if !ok || !same(a.Form, r.PostFormValue("form")) {
		p.show(w, http.StatusForbidden, "problem", again)
		return
	}
	secret := rand.Text()
	now := time.Now()
	p.mu.Lock()
	for k, c := range p.codes {
		if now.After(c.until) {
			delete(p.codes, k)
		}
	}
	p.codes[proof.Hash(secret)] = code{Result{a.Who, a.Key, a.Device, a.System}, a.Challenge, now.Add(codeTime)}
	p.mu.Unlock()
	p.forget(w)
	http.Redirect(w, r, a.Redirect+"?"+url.Values{api.ParamCode: {secret}, api.ParamState: {a.State}}.Encode(), http.StatusSeeOther)
}

// Redeem gives the app what the user has agreed to in the browser. It works once, and only with the key and the verifier
// that the sign-in was started with.
func (p *Pages) Redeem(secret, verifier, key string) (Result, bool) {
	p.mu.Lock()
	c, ok := p.codes[proof.Hash(secret)]
	delete(p.codes, proof.Hash(secret))
	p.mu.Unlock()
	return c.Result, ok && time.Now().Before(c.until) && same(c.Key, key) && same(c.challenge, proof.Hash(verifier))
}

// Line makes one short line of text from outside.
func Line(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !printable(r) }), " ")
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	return strings.TrimSpace(s)
}

func (p *Pages) show(w http.ResponseWriter, status int, name string, data any) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := pages.ExecuteTemplate(w, name, map[string]any{"About": p.about, "Provider": p.provider.Name(), "Data": data, "Style": template.CSS(style)}); err != nil {
		p.log.Error("cannot show a page", "page", name, "error", err)
	}
}
