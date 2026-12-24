// Package update finds releases on GitHub and checks that they are signed with the release key.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/github"
)

const (
	checkTimeout = 30 * time.Second
	maxSumsSize  = 1 << 20
)

// Config says where the releases are and which key signs them.
type Config struct {
	Repository string // "owner/repo"
	PublicKey  []byte // PEM, Ed25519
	// API and Site replace the GitHub addresses in tests.
	API, Site string
}

// Provider adds to the GitHub provider what it lacks: checking the signature of SHA256SUMS.
type Provider struct {
	*github.Provider
	key      ed25519.PublicKey
	client   *http.Client
	releases string
}

func New(c Config) (*Provider, error) {
	key, err := parseKey(c.PublicKey)
	if err != nil {
		return nil, err
	}
	// No overall timeout: it would also cut off slow downloads.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = checkTimeout
	client := &http.Client{Transport: transport}
	inner, err := github.New(github.Config{Repository: c.Repository, BaseURL: c.API, HTTPClient: client})
	if err != nil {
		return nil, err
	}
	site := c.Site
	if site == "" {
		site = "https://github.com"
	}
	return &Provider{inner, key, client, site + "/" + c.Repository + "/releases/"}, nil
}

func parseKey(data []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("the release key is not PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("cannot read the release key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("the release key is %T, not Ed25519", parsed)
	}
	return key, nil
}

// Check returns a newer release only if its archive is listed in a correctly signed SHA256SUMS.
func (p *Provider) Check(ctx context.Context, req updater.CheckRequest) (*updater.Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	r, err := p.Provider.Check(ctx, req)
	if r == nil || err != nil {
		return nil, err
	}
	// The signed name contains the version, so an old release cannot pose as a new one.
	name := fmt.Sprintf("ai-cli-interactive-v%s-%s-%s.tar.gz", r.Version, req.Platform, req.Arch)
	if r.Artifact.Filename != name {
		return nil, fmt.Errorf("release %s offers %q instead of %q", r.Version, r.Artifact.Filename, name)
	}
	base := p.releases + "download/v" + r.Version + "/"
	sums, err := p.fetch(ctx, base+"SHA256SUMS")
	if err != nil {
		return nil, err
	}
	sig, err := p.fetch(ctx, base+"SHA256SUMS.sig")
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(p.key, sums, sig) {
		return nil, fmt.Errorf("the signature of release %s is not valid", r.Version)
	}
	digest, err := findDigest(string(sums), name)
	if err != nil {
		return nil, err
	}
	r.Verification = &updater.Verification{DigestAlgo: "sha256", Digest: digest}
	return r, nil
}

// NotesURL returns the page of a release.
func (p *Provider) NotesURL(r *updater.Release) string { return p.releases + "tag/v" + r.Version }

func (p *Provider) fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxSumsSize+1))
	if err == nil && len(data) > maxSumsSize {
		err = fmt.Errorf("%s is too large", url)
	}
	return data, err
}

// findDigest reads the output of sha256sum.
func findDigest(sums, name string) ([]byte, error) {
	for line := range strings.Lines(sums) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			digest, err := hex.DecodeString(f[0])
			if err != nil || len(digest) != sha256.Size {
				return nil, fmt.Errorf("the checksum of %s is not valid", name)
			}
			return digest, nil
		}
	}
	return nil, fmt.Errorf("%s is not in SHA256SUMS", name)
}
