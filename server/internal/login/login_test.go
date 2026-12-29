package login_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/login"
	"foxterm/server/internal/testkit"
)

const here = "http://127.0.0.1:1/signed-in"

func setup(t *testing.T) (*testkit.Provider, *login.Pages, string) {
	t.Helper()
	p := testkit.NewProvider(t)
	p.Says(testkit.Verified("rani"))
	m := http.NewServeMux()
	s := httptest.NewServer(login.Protect(m))
	t.Cleanup(s.Close)
	pages, err := login.NewPages(login.NewProvider(p.Config(), s.URL), login.About{Server: s.URL, Release: "1.2.3", Source: "https://example.com/code"}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	pages.Register(m)
	return p, pages, s.URL
}

// begin goes to the question whether to sign in.
func begin(t *testing.T, a *testkit.App, verifier, redirect string) (b testkit.Browser, page string, at *url.URL, code *string) {
	t.Helper()
	b, code = testkit.NewBrowser(), new(string)
	b.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if r.URL.Path == api.RedirectPath {
			*code = r.URL.Query().Get(api.ParamCode)
			return http.ErrUseLastResponse
		}
		return nil
	}
	_, page, at, err := b.Open(a.Start(verifier, redirect, "state"))
	if err != nil {
		t.Fatal(err)
	}
	return b, page, at, code
}

func TestRedeem(t *testing.T) {
	_, pages, server := setup(t)
	a := testkit.NewApp(server)
	code := func() (string, string) {
		verifier := rand.Text() + rand.Text()
		b, page, _, code := begin(t, a, verifier, here)
		if _, _, _, err := b.Agree(server, testkit.Form(page)); err != nil || *code == "" {
			t.Fatal("no code", err)
		}
		return *code, verifier
	}
	c, v := code()
	r, ok := pages.Redeem(c, v, a.Device())
	if !ok || r.Who.Name != "rani" || !r.Who.Verified || !strings.HasSuffix(r.Who.Login, "|id-rani") || r.Key != a.Device() || r.Device != "PC" || r.System != "linux" {
		t.Error(r, ok)
	}
	if _, ok := pages.Redeem(c, v, a.Device()); ok {
		t.Error("a code works twice")
	}
	c, _ = code()
	if _, ok := pages.Redeem(c, "guess", a.Device()); ok {
		t.Error("without the verifier")
	}
	c, v = code()
	if _, ok := pages.Redeem(c, v, testkit.NewApp(server).Device()); ok {
		t.Error("with the key of another")
	}
	if _, ok := pages.Redeem("", "", ""); ok {
		t.Error("without anything")
	}
}

func TestWhereCodesGo(t *testing.T) {
	_, _, server := setup(t)
	a := testkit.NewApp(server)
	for _, to := range []string{"https://evil.example.com/signed-in", "http://127.0.0.1.evil.example.com:1/signed-in", "http://127.0.0.1:1@evil.example.com:80/signed-in", "http://localhost:1/signed-in",
		"http://192.168.1.2:1/signed-in", "http://127.0.0.1:1/other", "http://127.0.0.1/signed-in", "//evil.example.com/signed-in", "http://127.0.0.1:1/signed-in?x=1", ""} {
		if _, page, at, _ := begin(t, a, "v", to); testkit.Form(page) != "" || at.Path != api.PathSignIn {
			t.Errorf("%q: %s", to, page)
		}
	}
}

func TestOtherBrowsers(t *testing.T) {
	_, _, server := setup(t)
	a := testkit.NewApp(server)
	b, page, at, code := begin(t, a, "v", here)
	form := testkit.Form(page)
	for _, want := range []string{"PC", "rani", server, "1.2.3", "https://example.com/code"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not show %q: %s", want, page)
		}
	}
	other := testkit.NewBrowser()
	if status, _, _, _ := other.Agree(server, form); status != 403 {
		t.Error("another browser agrees:", status)
	}
	if status, _, _, _ := b.Agree(server, ""); status != 403 {
		t.Error("agreed without the form:", status)
	}
	if status, _, _, _ := other.Open(at.String()); status != 400 {
		t.Error("the answer of the provider works in another browser:", status)
	}
	if status, _, _, _ := b.Open(at.String()); status != 400 {
		t.Error("the answer of the provider works twice:", status)
	}
	if *code != "" {
		t.Error("a code without an agreement")
	}
	if _, _, _, err := b.Agree(server, form); err != nil || *code == "" {
		t.Error("the right one does not work any more", err)
	}
}

func TestProviderAnswers(t *testing.T) {
	p, _, server := setup(t)
	a := testkit.NewApp(server)
	p.Nonce("of-another")
	if _, page, _, _ := begin(t, a, "v", here); testkit.Form(page) != "" || !strings.Contains(page, "did not confirm") {
		t.Error("the answer for another sign-in is taken:", page)
	}
	p.Nonce("")
	// Text of others is only text, on one line.
	p.Says(map[string]any{"sub": "x", "name": "<script>alert(1)</script>\u202e\n" + strings.Repeat("x", 500), "email": "a@b\"><img>"})
	_, page, _, _ := begin(t, a, "v", here)
	if strings.Contains(page, "<script") || strings.Contains(page, "<img") || strings.Contains(page, "\u202e") || strings.Contains(page, strings.Repeat("x", 200)) {
		t.Error(page)
	}
	// A provider that is down does not stop the server, and is asked again.
	down := httptest.NewServer(http.NotFoundHandler())
	c := p.Config()
	c.Issuer = down.URL
	if _, err := login.NewProvider(c, server).Start(t.Context(), "s", "n", "v"); err == nil {
		t.Error("no error")
	}
	down.Close()
}

func TestVerified(t *testing.T) {
	p, pages, server := setup(t)
	for name, c := range map[string]struct {
		claims map[string]any
		want   bool
	}{
		"yes": {map[string]any{"email": "a@b", "email_verified": true}, true}, "no": {map[string]any{"email": "a@b", "email_verified": false}, false},
		"text": {map[string]any{"email": "a@b", "email_verified": "true"}, false}, "nothing": {map[string]any{"email": "a@b"}, false}, "no address": {map[string]any{"email_verified": true}, false},
	} {
		c.claims["sub"] = "x"
		p.Says(c.claims)
		a := testkit.NewApp(server)
		b, page, _, code := begin(t, a, "v", here)
		_, _, _, _ = b.Agree(server, testkit.Form(page))
		if r, ok := pages.Redeem(*code, "v", a.Device()); !ok || r.Who.Verified != c.want {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestHeaders(t *testing.T) {
	_, _, server := setup(t)
	r, err := http.Get(server + api.PathInvite)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	_, page, _, _ := testkit.NewBrowser().Open(server + api.PathInvite)
	style := regexp.MustCompile(`(?s)<style>(.*)</style>`).FindStringSubmatch(page)
	h := sha256.Sum256([]byte(style[1]))
	if policy := r.Header.Get("Content-Security-Policy"); !strings.Contains(policy, base64.StdEncoding.EncodeToString(h[:])) || !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Error("the policy does not allow the style of the page, or allows frames:", policy)
	}
	if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Error(r.Header)
	}
}

func TestGitHub(t *testing.T) {
	var verifier string
	m := http.NewServeMux()
	m.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		verifier = r.PostFormValue("code_verifier")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"bearer"}`))
	})
	user, emails := `{"id":42,"login":"rani-dev","name":null}`, `[{"email":"old@example.com","primary":false,"verified":true},{"email":"rani@example.com","primary":true,"verified":true}]`
	m.HandleFunc("GET /user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" {
			w.WriteHeader(401)
		}
		_, _ = w.Write([]byte(user))
	})
	m.HandleFunc("GET /user/emails", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(emails)) })
	s := httptest.NewServer(m)
	defer s.Close()
	g := login.NewGitHubForTest(oauth2.Endpoint{AuthURL: s.URL + "/auth", TokenURL: s.URL + "/token"}, s.URL)
	to, err := g.Start(t.Context(), "state", "nonce", "verifier")
	if u, _ := url.Parse(to); err != nil || u.Query().Get("code_challenge") != proof.Hash("verifier") || u.Query().Get("state") != "state" {
		t.Error(to, err)
	}
	p, err := g.Finish(t.Context(), "code", "nonce", "verifier")
	if err != nil || p != (login.Person{Login: "github.com|42", Name: "rani-dev", Email: "rani@example.com", Verified: true}) || verifier != "verifier" {
		t.Errorf("%+v %v", p, err)
	}
	emails = `[{"email":"rani@example.com","primary":true,"verified":false}]`
	if p, err := g.Finish(t.Context(), "code", "nonce", "verifier"); err != nil || p.Verified {
		t.Errorf("%+v %v", p, err)
	}
	user = `{}`
	if p, err := g.Finish(t.Context(), "code", "nonce", "verifier"); err == nil {
		t.Errorf("nobody: %+v", p)
	}
}
