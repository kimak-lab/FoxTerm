// Package login finds out who somebody is, with the provider of the server and the browser of the user.
package login

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"foxterm/server/internal/config"
)

// Person is who the provider says that somebody is.
type Person struct {
	// Login is the provider and its ID for the person. It never changes, unlike the address and the name.
	Login string
	Name  string
	Email string
	// Verified is set only if the provider says that the address is really theirs.
	Verified bool
}

// Provider is who people sign in with.
type Provider interface {
	// Name is what people know it as.
	Name() string
	// Start returns the page of the provider.
	Start(ctx context.Context, state, nonce, verifier string) (string, error)
	// Finish asks the provider who has come back with this code.
	Finish(ctx context.Context, code, nonce, verifier string) (Person, error)
}

const (
	providerTimeout = 15 * time.Second
	maxAnswer       = 1 << 20
	// CallbackPath is where the provider sends the browser. It is in the settings there.
	CallbackPath = "/callback"
)

func NewProvider(l config.Login, server string) Provider {
	c := oauth2.Config{ClientID: l.ClientID, ClientSecret: l.ClientSecret, RedirectURL: server + CallbackPath}
	client := &http.Client{Timeout: providerTimeout}
	if l.Kind == "github" {
		c.Endpoint = oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token"}
		c.Scopes = []string{"read:user", "user:email"}
		return &github{c, client, "https://api.github.com"}
	}
	c.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	return &openID{issuer: l.Issuer, oauth: c, client: client}
}

func same(a, b string) bool { return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

type openID struct {
	issuer string
	oauth  oauth2.Config
	client *http.Client

	mu       sync.Mutex
	provider *oidc.Provider
}

func (o *openID) Name() string {
	if u, err := url.Parse(o.issuer); err == nil {
		return u.Host
	}
	return o.issuer
}

// find asks the provider for its addresses, until it has answered once. So the server starts also while that is down.
func (o *openID) find(ctx context.Context) (*oidc.Provider, oauth2.Config, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider == nil {
		// The provider fetches its keys later with this context, so it must not end with the request.
		p, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), o.client), o.issuer)
		if err != nil {
			return nil, oauth2.Config{}, err
		}
		o.provider = p
	}
	c := o.oauth
	c.Endpoint = o.provider.Endpoint()
	return o.provider, c, nil
}

func (o *openID) Start(ctx context.Context, state, nonce, verifier string) (string, error) {
	_, c, err := o.find(ctx)
	if err != nil {
		return "", err
	}
	return c.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

func (o *openID) Finish(ctx context.Context, code, nonce, verifier string) (Person, error) {
	p, c, err := o.find(ctx)
	if err != nil {
		return Person{}, err
	}
	t, err := c.Exchange(oidc.ClientContext(ctx, o.client), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Person{}, err
	}
	raw, _ := t.Extra("id_token").(string)
	id, err := p.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(ctx, raw)
	if err != nil {
		return Person{}, err
	}
	if !same(nonce, id.Nonce) { // the library leaves this to us
		return Person{}, errors.New("the answer is for another sign-in")
	}
	var claims struct {
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
		Verified any    `json:"email_verified"` // some say it as text, and some not at all. Only true counts.
	}
	if err := id.Claims(&claims); err != nil {
		return Person{}, err
	}
	if claims.Name == "" {
		claims.Name = claims.Username
	}
	return Person{Login: id.Issuer + "|" + id.Subject, Name: claims.Name, Email: claims.Email, Verified: claims.Verified == true && claims.Email != ""}, nil
}

type github struct {
	oauth  oauth2.Config
	client *http.Client
	api    string
}

func (g *github) Name() string { return "github.com" }

func (g *github) Start(_ context.Context, state, _, verifier string) (string, error) {
	return g.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)), nil
}

func (g *github) Finish(ctx context.Context, code, _, verifier string) (Person, error) {
	t, err := g.oauth.Exchange(context.WithValue(ctx, oauth2.HTTPClient, g.client), code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Person{}, err
	}
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := g.get(ctx, t, "/user", &user); err != nil {
		return Person{}, err
	}
	if user.ID == 0 {
		return Person{}, errors.New("GitHub does not say who this is")
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := g.get(ctx, t, "/user/emails", &emails); err != nil {
		return Person{}, err
	}
	// The name of an account can go to somebody else, its number cannot.
	p := Person{Login: "github.com|" + strconv.FormatInt(user.ID, 10), Name: user.Name}
	if p.Name == "" {
		p.Name = user.Login
	}
	for _, e := range emails {
		if e.Primary {
			p.Email, p.Verified = e.Email, e.Verified
		}
	}
	return p, nil
}

func (g *github) get(ctx context.Context, t *oauth2.Token, path string, v any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api+path, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Accept", "application/vnd.github+json")
	t.SetAuthHeader(r)
	res, err := g.client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub answers %s", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(v)
}
