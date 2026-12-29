// Package testkit has a login provider, a browser, and an app for the tests.
package testkit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/config"
)

// Provider signs in whoever Claims says, and checks PKCE as real ones do.
type Provider struct {
	*httptest.Server
	mu     sync.Mutex
	claims map[string]any
	nonce  string
	codes  map[string]url.Values
}

func NewProvider(t testing.TB) *Provider {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: k, KeyID: "1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &Provider{codes: map[string]url.Values{}}
	m := http.NewServeMux()
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	m.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		write(w, map[string]any{"issuer": p.URL, "authorization_endpoint": p.URL + "/auth", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	m.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
		write(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: k.Public(), KeyID: "1", Algorithm: "RS256", Use: "sig"}}})
	})
	m.HandleFunc("/auth", func(w http.ResponseWriter, r *http.Request) {
		q, code := r.URL.Query(), rand.Text()
		p.mu.Lock()
		p.codes[code] = q
		p.mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}}.Encode(), http.StatusFound)
	})
	m.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		q := p.codes[r.PostFormValue("code")]
		delete(p.codes, r.PostFormValue("code"))
		sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
		if q == nil || q.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(sum[:]) || q.Get("code_challenge_method") != "S256" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		c := map[string]any{"iss": p.URL, "aud": q.Get("client_id"), "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "nonce": q.Get("nonce")}
		if p.nonce != "" {
			c["nonce"] = p.nonce
		}
		for k, v := range p.claims {
			c[k] = v
		}
		raw, err := jwt.Signed(signer).Claims(c).Serialize()
		if err != nil {
			t.Error(err)
		}
		write(w, map[string]any{"access_token": "x", "token_type": "Bearer", "id_token": raw})
	})
	p.Server = httptest.NewServer(m)
	t.Cleanup(p.Close)
	return p
}

// Says is who signs in from now on. A name becomes a person with a verified address.
func (p *Provider) Says(claims map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.claims = claims
}

func Verified(name string) map[string]any {
	return map[string]any{"sub": "id-" + name, "name": name, "email": name + "@example.com", "email_verified": true}
}

// Nonce makes the provider answer for another sign-in.
func (p *Provider) Nonce(n string) { p.mu.Lock(); p.nonce = n; p.mu.Unlock() }

func (p *Provider) Config() config.Login {
	return config.Login{Kind: "oidc", Issuer: p.URL, ClientID: "foxterm", ClientSecret: "x"}
}

// Browser is one with a user who presses the button of the form.
type Browser struct{ *http.Client }

func NewBrowser() Browser {
	jar, _ := cookiejar.New(nil)
	return Browser{&http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

func read(r *http.Response, err error) (int, string, *url.URL, error) {
	if err != nil {
		return 0, "", nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	return r.StatusCode, string(b), r.Request.URL, err
}

func (b Browser) Open(address string) (int, string, *url.URL, error) { return read(b.Get(address)) }

var hidden = regexp.MustCompile(`name="form" value="([^"]*)"`)

// Form returns the secret of the form on a page.
func Form(page string) string {
	if m := hidden.FindStringSubmatch(page); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func (b Browser) Agree(server, form string) (int, string, *url.URL, error) {
	return read(b.PostForm(server+"/approve", url.Values{"form": {form}}))
}

// App is what FoxTerm does, for one server.
type App struct {
	Server string
	Key    ed25519.PrivateKey
	Token  string
	HTTP   *http.Client
}

func NewApp(server string) *App {
	_, k, _ := ed25519.GenerateKey(nil)
	return &App{Server: server, Key: k, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (a *App) Device() string { return proof.Thumbprint(a.Key.Public().(ed25519.PublicKey)) }

// Start is the address that the app opens in the browser.
func (a *App) Start(verifier, redirect, state string) string {
	return a.Server + api.PathSignIn + "?" + url.Values{api.ParamChallenge: {proof.Hash(verifier)}, api.ParamKey: {a.Device()}, api.ParamRedirect: {redirect},
		api.ParamState: {state}, api.ParamDevice: {"PC"}, api.ParamSystem: {"linux"}}.Encode()
}

// SignIn signs in whoever the provider says. The browser stops before it calls the app.
func (a *App) SignIn(ctx context.Context) error {
	verifier := rand.Text() + rand.Text()
	b := NewBrowser()
	var back *url.URL
	b.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if r.URL.Path == api.RedirectPath {
			back = r.URL
			return http.ErrUseLastResponse
		}
		return nil
	}
	_, page, _, err := b.Open(a.Start(verifier, "http://127.0.0.1:1"+api.RedirectPath, "state"))
	if err != nil {
		return err
	}
	if _, _, _, err := b.Agree(a.Server, Form(page)); err != nil {
		return err
	}
	if back == nil || back.Query().Get(api.ParamState) != "state" {
		return errors.New("the browser did not come back: " + page)
	}
	var t api.Token
	err = a.Do(ctx, "POST", api.PathToken, api.TokenRequest{Code: back.Query().Get(api.ParamCode), Verifier: verifier}, &t)
	a.Token = t.Token
	return err
}

// Path fills in the IDs of an address of package api.
func Path(pattern string, ids ...string) string {
	for _, id := range ids {
		i, j := strings.Index(pattern, "{"), strings.Index(pattern, "}")
		pattern = pattern[:i] + url.PathEscape(id) + pattern[j+1:]
	}
	return pattern
}

func (a *App) Request(ctx context.Context, method, path string, in any) *http.Request {
	body, _ := json.Marshal(in)
	r, err := http.NewRequestWithContext(ctx, method, a.Server+path, bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	r.Header.Set(proof.Header, proof.New(a.Key, method, a.Server+path, a.Token, time.Now()))
	if a.Token != "" {
		r.Header.Set("Authorization", proof.Scheme+" "+a.Token)
	}
	return r
}

// Do returns an *api.Error if the server refuses.
func (a *App) Do(ctx context.Context, method, path string, in, out any) error {
	res, err := a.HTTP.Do(a.Request(ctx, method, path, in))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		e := &api.Error{}
		if err := json.NewDecoder(res.Body).Decode(e); err != nil || e.Code == "" {
			return errors.New(res.Status)
		}
		return e
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// Code is what the server has refused with, or empty.
func Code(err error) api.Code {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.Code
	}
	return ""
}
