package signer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
)

const secret = "0123456789abcdef0123456789abcdef"

func start(t *testing.T, dir string) (*Client, *Server, *bytes.Buffer) {
	t.Helper()
	keys, err := OpenKeys(dir, secret)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	s := NewServer(keys, slog.New(slog.NewTextHandler(&log, nil)))
	short, err := os.MkdirTemp("", "s") // the path of a socket cannot be long
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(short, "x", "s.sock")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, socket) }()
	c := NewClient(socket)
	t.Cleanup(func() {
		c.http.CloseIdleConnections()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		os.RemoveAll(short)
	})
	for range 100 {
		if c.Health(t.Context()) == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0o600 {
		t.Error("others can open the socket:", info, err)
	}
	return c, s, &log
}

func TestSigner(t *testing.T) {
	dir := t.TempDir()
	c, _, log := start(t, dir)
	ctx := t.Context()
	org := rand.Text()
	der, err := c.CreateOrg(ctx, org)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := c.CreateOrg(ctx, org); err != nil || !bytes.Equal(der, again) {
		t.Error("asking again makes another key", err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	device, _, _ := ed25519.GenerateKey(nil)
	if _, err := c.Issue(ctx, cert.Identity{Org: org, Member: "rani", Generation: 2, Groups: make([]string, MaxGroups+1)}, device, cert.Host); err == nil || !strings.Contains(err.Error(), "at most 50 groups") {
		t.Error("too many groups:", err)
	}
	x, err := c.Issue(ctx, cert.Identity{Org: org, Member: "rani", Generation: 2, Groups: []string{"ops"}}, device, cert.Host)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := cert.Verify([]*x509.Certificate{x}, root, cert.Host, time.Now()); err != nil || id.Member != "rani" || id.Generation != 2 {
		t.Error(id, err)
	}
	if x.NotAfter.After(time.Now().Add(Lifetime + time.Minute)) {
		t.Error("valid until", x.NotAfter)
	}
	l := revocation.List{Org: org, Epoch: 1, Number: 1, Members: map[string]int64{"budi": revocation.All}}
	s, err := c.SignRevocations(ctx, l)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), org, s); err != nil || !got.Revokes("budi", 1, "") {
		t.Error(got, err)
	}

	unknown := rand.Text()
	for name, err := range map[string]error{
		"certificate of an unknown organization": second(c.Issue(ctx, cert.Identity{Org: unknown, Member: "x", Generation: 1}, device, cert.Client)),
		"list of an unknown organization":        second(c.SignRevocations(ctx, revocation.List{Org: unknown, Epoch: 1, Number: 1})),
		"no side":                                second(c.Issue(ctx, cert.Identity{Org: org, Member: "x", Generation: 1}, device, 0)),
		"no key":                                 second(c.Issue(ctx, cert.Identity{Org: org, Member: "x", Generation: 1}, nil, cert.Client)),
		"path as an ID":                          second(c.CreateOrg(ctx, "../../x")),
	} {
		if err == nil {
			t.Errorf("%s: worked", name)
		}
	}

	// The key is nowhere in what this process writes.
	body, err := os.ReadFile(filepath.Join(dir, org+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(dir, org+".json")); info.Mode().Perm() != 0o600 {
		t.Error("others can read the file")
	}
	keys, _ := OpenKeys(dir, secret)
	a, err := keys.open(org)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, a.key.Seed()) || strings.Contains(string(body), string(mustJSON(a.key.Seed()))) || bytes.Contains(log.Bytes(), a.key.Seed()) {
		t.Error("the key is in the clear")
	}
	if !strings.Contains(log.String(), "issued a certificate") || !strings.Contains(log.String(), "member=rani") {
		t.Error("not logged:", log)
	}
	if _, err := OpenKeys(dir, secret+"x"); err == nil || !strings.Contains(err.Error(), "FOXTERM_KEYS_SECRET") {
		t.Error("another secret:", err)
	}
	// The file of one organization does not work for another.
	other := rand.Text()
	if err := os.WriteFile(filepath.Join(dir, other+".json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := keys.open(other); err == nil {
		t.Error("a copied key works for another organization")
	}
}

func TestLimit(t *testing.T) {
	c, s, log := start(t, t.TempDir())
	org, other := rand.Text(), rand.Text()
	for _, o := range []string{org, other} {
		if _, err := c.CreateOrg(t.Context(), o); err != nil {
			t.Fatal(err)
		}
	}
	device, _, _ := ed25519.GenerateKey(nil)
	issue := func(o string) error {
		return second(c.Issue(t.Context(), cert.Identity{Org: o, Member: "x", Generation: 1}, device, cert.Client))
	}
	if err := issue(org); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.issued[org] = perHour
	s.mu.Unlock()
	if issue(org) == nil || !strings.Contains(log.String(), "too many") {
		t.Error("no limit")
	}
	if err := issue(other); err != nil {
		t.Error("another organization has to wait too:", err)
	}
}

func TestCreateAtOnce(t *testing.T) {
	dir := t.TempDir()
	org := rand.Text()
	var all sync.WaitGroup
	roots := make([][]byte, 8)
	for i := range roots {
		all.Go(func() {
			keys, err := OpenKeys(dir, secret)
			if err != nil {
				t.Error(err)
				return
			}
			root, err := keys.Create(org, time.Now())
			if err != nil {
				t.Error(err)
				return
			}
			roots[i] = root.Raw
		})
	}
	all.Wait()
	for _, r := range roots {
		if !bytes.Equal(r, roots[0]) {
			t.Fatal("two keys for one organization")
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "new-*")); len(left) > 0 {
		t.Error("files are left:", left)
	}
}
