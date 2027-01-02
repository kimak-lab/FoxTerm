// Package orgserver talks to the servers of organizations, and receives the browser after a sign-in.
package orgserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

const (
	// headStart is how long HTTP/3 has before HTTPS is tried too.
	headStart = 500 * time.Millisecond
	// remember is how long the way that has worked is taken without trying again. A laptop changes its network.
	remember = 10 * time.Minute
	timeout  = 20 * time.Second
	// imageTimeout is for an image of an issue, which is large.
	imageTimeout = time.Minute
	maxBody      = 4 << 20
)

// Client implements org.Server. It prefers HTTP/3, and uses HTTPS where UDP is blocked.
type Client struct {
	fast *http.Client
	safe *http.Client

	mu   sync.Mutex
	ways map[string]way // by address
}

type way struct {
	client *http.Client
	until  time.Time
}

// New uses the certificate authorities of the system if roots is nil.
func New(roots *x509.CertPool) *Client {
	conf := func() *tls.Config { return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots} }
	// A redirect would take the token to another address.
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	https := http.DefaultTransport.(*http.Transport).Clone()
	https.TLSClientConfig = conf()
	// A connection of a network that is gone must not hold up the news about who was removed. Both ways notice it within
	// ten seconds. Over HTTPS, all requests share one connection, and without this each new one would be sent into it too,
	// until the system gives up on it, which can take a quarter of an hour.
	https.HTTP2 = &http.HTTP2Config{SendPingTimeout: 3 * time.Second, PingTimeout: 5 * time.Second}
	return &Client{
		fast: &http.Client{Transport: &http3.Transport{TLSClientConfig: conf(), QUICConfig: &quic.Config{HandshakeIdleTimeout: 5 * time.Second, KeepAlivePeriod: 3 * time.Second, MaxIdleTimeout: 10 * time.Second}}, CheckRedirect: stay},
		safe: &http.Client{Transport: https, CheckRedirect: stay},
		ways: map[string]way{},
	}
}

// find returns the way to a server, with what the server says about itself if it was just asked.
func (c *Client) find(ctx context.Context, address string) (*http.Client, *api.Server, error) {
	if strings.HasPrefix(address, "http:") {
		return c.safe, nil, nil
	}
	c.mu.Lock()
	w, ok := c.ways[address]
	c.mu.Unlock()
	if ok && time.Now().Before(w.until) {
		return w.client, nil, nil
	}
	type result struct {
		client *http.Client
		about  api.Server
		err    error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan result, 2)
	ask := func(client *http.Client) {
		var about api.Server
		err := send(ctx, client, address, "GET", api.PathServer, nil, nil, &about)
		results <- result{client, about, err}
	}
	go ask(c.fast)
	start := time.NewTimer(headStart)
	defer start.Stop()
	waiting, second := 1, false
	for {
		select {
		case <-start.C:
			if !second {
				second, waiting = true, waiting+1
				go ask(c.safe)
			}
		case r := <-results:
			waiting--
			if r.err == nil {
				c.mu.Lock()
				c.ways[address] = way{r.client, time.Now().Add(remember)}
				c.mu.Unlock()
				return r.client, &r.about, nil
			}
			if !second {
				start.Reset(0)
			} else if waiting == 0 || r.client == c.safe {
				return nil, nil, r.err // HTTPS says best what is wrong
			}
		}
	}
}

func (c *Client) forget(address string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.ways, address)
}

func (c *Client) About(ctx context.Context, address string) (api.Server, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, about, err := c.find(ctx, address)
	if err != nil {
		return api.Server{}, explain(address, err)
	}
	if about == nil {
		about = &api.Server{}
		err = c.request(ctx, client, address, "GET", api.PathServer, nil, nil, about)
	}
	return *about, explain(address, err)
}

func (c *Client) Call(ctx context.Context, address string, as org.Credentials, method, path string, in, out any) error {
	limit := timeout
	if strings.HasSuffix(path, "/images") || strings.Contains(path, "/images/") {
		limit = imageTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	client, _, err := c.find(ctx, address)
	if err == nil {
		err = c.request(ctx, client, address, method, path, &as, in, out)
	}
	return explain(address, err)
}

// request tries a second time only if that cannot do anything twice.
func (c *Client) request(ctx context.Context, client *http.Client, address, method, path string, as *org.Credentials, in, out any) error {
	err := send(ctx, client, address, method, path, as, in, out)
	if err == nil || answered(err) || ctx.Err() != nil {
		return err
	}
	c.forget(address)
	if method != "GET" {
		return err
	}
	client, _, err = c.find(ctx, address)
	if err != nil {
		return err
	}
	return send(ctx, client, address, method, path, as, in, out)
}

func answered(err error) bool {
	_, ok := errors.AsType[*api.Error](err)
	_, odd := errors.AsType[*unexpected](err)
	return ok || odd
}

// unexpected is an answer that is not from FoxTerm Server.
type unexpected struct{ status string }

func (e *unexpected) Error() string { return "this is no FoxTerm Server (" + e.status + ")" }

func send(ctx context.Context, client *http.Client, address, method, path string, as *org.Credentials, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, address+path, body)
	if err != nil {
		return err
	}
	r.Header.Set("User-Agent", "FoxTerm")
	if in != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if as != nil {
		r.Header.Set(proof.Header, proof.New(as.Key, method, address+path, as.Token, time.Now()))
		if as.Token != "" {
			r.Header.Set("Authorization", proof.Scheme+" "+as.Token)
		}
	}
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		e := &api.Error{}
		if json.Unmarshal(answer, e) != nil || e.Code == "" || e.Message == "" {
			return &unexpected{res.Status}
		}
		if m := []rune(e.Message); len(m) > 500 {
			e.Message = string(m[:500]) + "…"
		}
		return e
	}
	if out == nil {
		return nil
	}
	if json.Unmarshal(answer, out) != nil {
		return &unexpected{res.Status}
	}
	return nil
}

// explain says in words what the user can do something about.
func explain(address string, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*api.Error](err); ok || errors.Is(err, context.Canceled) {
		return err
	}
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return fmt.Errorf("The certificate of %s is not trusted: %w", address, err)
	}
	return &org.Unreachable{Err: fmt.Errorf("Cannot reach %s: %w", address, err)}
}
