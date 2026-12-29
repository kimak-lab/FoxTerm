package signer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

const (
	// Lifetime is how long a certificate is good. The API cannot ask for more.
	Lifetime = 24 * time.Hour
	// backdate helps computers whose clock is a little behind.
	backdate = time.Minute
	// perHour is far more than an organization needs, with a new certificate every hour. It limits what somebody can
	// collect who has broken into the API, and makes them show up in the log.
	perHour = 20000
	// MaxGroups keeps a certificate small: computers send it each time that they connect.
	MaxGroups  = 50
	maxGroupID = 64
	maxBody    = 4 << 20
	timeout    = 10 * time.Second
)

type issueRequest struct {
	Org        string    `json:"org"`
	Member     string    `json:"member"`
	Generation int64     `json:"generation"`
	Groups     []string  `json:"groups"`
	Device     []byte    `json:"device"`
	Side       cert.Side `json:"side"`
}

// Server answers the API over a Unix socket.
type Server struct {
	keys *Keys
	log  *slog.Logger
	now  func() time.Time

	mu     sync.Mutex
	hour   time.Time
	issued map[string]int
}

func NewServer(keys *Keys, log *slog.Logger) *Server {
	return &Server{keys: keys, log: log, now: time.Now, issued: map[string]int{}}
}

func (s *Server) allow(org string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.now().Truncate(time.Hour); !h.Equal(s.hour) {
		s.hour = h
		clear(s.issued)
	}
	s.issued[org]++
	return s.issued[org] <= perHour
}

var errLimit = errors.New("too many certificates for this organization in this hour")

func (s *Server) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	m.HandleFunc("POST /organizations", answer(func(in string) ([]byte, error) {
		root, err := s.keys.Create(in, s.now())
		if err != nil {
			return nil, err
		}
		s.log.Info("key of an organization", "org", in)
		return root.Raw, nil
	}))
	m.HandleFunc("POST /revocations", answer(func(in revocation.List) (revocation.Signed, error) {
		a, err := s.keys.open(in.Org)
		if err != nil {
			return revocation.Signed{}, err
		}
		out, err := revocation.Sign(a.key, in)
		if err == nil {
			s.log.Info("signed a list of revocations", "org", in.Org, "epoch", in.Epoch, "number", in.Number, "members", len(in.Members), "devices", len(in.Devices))
		}
		return out, err
	}))
	m.HandleFunc("POST /certificates", answer(func(in issueRequest) ([]byte, error) {
		a, err := s.keys.open(in.Org)
		if err != nil {
			return nil, err
		}
		if len(in.Device) != ed25519.PublicKeySize {
			return nil, errors.New("not an Ed25519 key")
		}
		if len(in.Groups) > MaxGroups || slices.ContainsFunc(in.Groups, func(g string) bool { return g == "" || len(g) > maxGroupID }) {
			return nil, fmt.Errorf("a member can be in at most %d groups", MaxGroups)
		}
		device := proof.Thumbprint(in.Device)
		if !s.allow(in.Org) {
			s.log.Warn("refused a certificate: too many in this hour", "org", in.Org, "member", in.Member, "device", device)
			return nil, errLimit
		}
		now := s.now()
		x, err := cert.Issue(a.root, a.key, in.Device, cert.Identity{Org: in.Org, Member: in.Member, Generation: in.Generation, Groups: in.Groups}, in.Side, now.Add(-backdate), now.Add(Lifetime))
		if err != nil {
			return nil, err
		}
		s.log.Info("issued a certificate", "org", in.Org, "member", in.Member, "generation", in.Generation, "device", device, "side", int(in.Side), "serial", x.SerialNumber.Text(16))
		return x.Raw, nil
	}))
	return m
}

func answer[In, Out any](fn func(In) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		out, err := fn(in)
		if err != nil {
			code := http.StatusInternalServerError
			switch {
			case errors.Is(err, ErrUnknown):
				code = http.StatusNotFound
			case errors.Is(err, errLimit):
				code = http.StatusTooManyRequests
			}
			http.Error(w, err.Error(), code)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}
}

// Serve answers on a socket that only the user of this process can open, until ctx ends.
func (s *Server) Serve(ctx context.Context, socket string) error {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return err
	}
	if c, err := net.Dial("unix", socket); err == nil {
		c.Close()
		return fmt.Errorf("another signer answers on %s", socket)
	}
	if err := os.Remove(socket); err != nil && !errors.Is(err, fs.ErrNotExist) { // of one that was killed
		return err
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		l.Close()
		return err
	}
	h := &http.Server{Handler: s.handler(), ReadTimeout: timeout, WriteTimeout: timeout}
	stop := context.AfterFunc(ctx, func() {
		c, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = h.Shutdown(c)
	})
	defer stop()
	if err := h.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Client is how the API asks.
type Client struct{ http *http.Client }

func NewClient(socket string) *Client {
	return &Client{&http.Client{Timeout: timeout, Transport: &http.Transport{MaxIdleConns: 4, IdleConnTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		}}}}
}

func ask[Out any](ctx context.Context, c *Client, path string, in any) (out Out, err error) {
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://signer"+path, bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	res, err := c.http.Do(r)
	if err != nil {
		return out, fmt.Errorf("the signer does not answer: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		why, _ := io.ReadAll(io.LimitReader(res.Body, 1<<10))
		return out, fmt.Errorf("the signer refuses: %s", bytes.TrimSpace(why))
	}
	return out, json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(&out)
}

// Health says whether the signer answers.
func (c *Client) Health(ctx context.Context) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://signer/health", nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(r)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// CreateOrg returns the certificate of a new organization.
func (c *Client) CreateOrg(ctx context.Context, org string) ([]byte, error) {
	return ask[[]byte](ctx, c, "/organizations", org)
}

func (c *Client) SignRevocations(ctx context.Context, l revocation.List) (revocation.Signed, error) {
	return ask[revocation.Signed](ctx, c, "/revocations", l)
}

// Issue returns a certificate for the key of a device.
func (c *Client) Issue(ctx context.Context, id cert.Identity, device ed25519.PublicKey, side cert.Side) (*x509.Certificate, error) {
	der, err := ask[[]byte](ctx, c, "/certificates", issueRequest{id.Org, id.Member, id.Generation, id.Groups, device, side})
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}
