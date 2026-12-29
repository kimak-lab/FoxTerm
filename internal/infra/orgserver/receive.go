package orgserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

const donePage = `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>FoxTerm</title></head><body><h1>Go back to FoxTerm</h1><p>You can close this page.</p></body></html>`

// ErrAgent is for a browser that belongs to an AI session.
var ErrAgent = errors.New("The browser that finished this sign-in was started in an AI session, so FoxTerm did not take it. Close that browser, and try again.")

type receiver struct {
	listener net.Listener
	server   *http.Server
	found    chan result // with the state, which Wait compares
	isAgent  func(net.Conn) bool
}

type result struct {
	code, state string
	agent       bool
}

type connKey struct{}

// Receive waits for the browser on this computer. isAgent says whether an AI session is at the other end of a connection.
func Receive(isAgent func(net.Conn) bool) (org.Receiver, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	r := &receiver{listener: l, found: make(chan result), isAgent: isAgent}
	r.server = &http.Server{
		Handler: r, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) },
	}
	go func() { _ = r.server.Serve(l) }()
	return r, nil
}

func (r *receiver) Redirect() string {
	return "http://" + r.listener.Addr().String() + api.RedirectPath
}

// Any page in the browser can send requests here. None of them can know the state, or choose another host.
func (r *receiver) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if q.Method != http.MethodGet || q.Host != r.listener.Addr().String() || q.URL.Path != api.RedirectPath {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	p := q.URL.Query()
	c, _ := q.Context().Value(connKey{}).(net.Conn)
	found := result{code: p.Get(api.ParamCode), state: p.Get(api.ParamState), agent: c == nil || r.isAgent(c)}
	if found.code == "" || found.state == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	select {
	case r.found <- found:
		_, _ = w.Write([]byte(donePage))
	case <-q.Context().Done():
	}
}

func (r *receiver) Wait(ctx context.Context, state string) (string, error) {
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case f := <-r.found:
			if subtle.ConstantTimeCompare([]byte(f.state), []byte(state)) != 1 {
				continue // not from this sign-in
			}
			if f.agent {
				return "", ErrAgent
			}
			return f.code, nil
		}
	}
}

// Close lets the browser finish the page.
func (r *receiver) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	go func() {
		defer cancel()
		if r.server.Shutdown(ctx) != nil {
			r.server.Close()
		}
	}()
}
