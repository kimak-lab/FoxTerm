// Package doctor checks what the server needs, and says what to do. What it writes has no secrets in it, so that people
// can show it to others.
package doctor

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/config"
	"foxterm/server/internal/login"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
)

const (
	timeout  = 10 * time.Second
	renewAt  = 14 * 24 * time.Hour
	maxClock = proof.Age / 2
)

type check struct {
	name string
	// note is set for what may only look wrong from here.
	note bool
	run  func(context.Context) (string, error)
}

// Run checks one thing after the other, so that one that hangs is easy to see. It returns an error if something is wrong.
func Run(ctx context.Context, c config.API, w io.Writer) error {
	wrong := 0
	for _, x := range checks(c) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		says, err := x.run(ctx)
		cancel()
		switch {
		case err == nil:
			fmt.Fprintf(w, "ok       %s%s\n", x.name, says)
		case x.note:
			fmt.Fprintf(w, "look     %s: %v\n", x.name, err)
		default:
			wrong++
			fmt.Fprintf(w, "problem  %s: %v\n", x.name, err)
		}
	}
	if wrong > 0 {
		return fmt.Errorf("%d of these need your attention", wrong)
	}
	return nil
}

func checks(c config.API) []check {
	out := []check{
		{"database", false, func(ctx context.Context) (string, error) {
			s, err := store.Open(ctx, c.Database)
			if err != nil {
				return "", err
			}
			s.Close()
			return "", nil
		}},
		{"signer", false, func(ctx context.Context) (string, error) { return "", signer.NewClient(c.Signer).Health(ctx) }},
		{"login provider", false, func(ctx context.Context) (string, error) {
			p := login.NewProvider(c.Login, c.URL)
			_, err := p.Start(ctx, "x", "x", "x")
			return ", which must send people back to " + c.URL + login.CallbackPath, err
		}},
		{"clock", false, func(ctx context.Context) (string, error) { return clock(ctx, c) }},
	}
	if c.Local() {
		return append(out, check{"address " + c.URL, true, func(ctx context.Context) (string, error) {
			if _, err := reach(ctx, &http.Transport{}, c.URL); err != nil {
				return ", which cannot be checked from inside of a container. Open it in a browser on this computer", nil
			}
			return ", which answers, and only works on this computer", nil
		}})
	}
	// From inside of a container or a network, the address can be out of reach although others can use it.
	h3 := &http3.Transport{}
	return append(out,
		check{"HTTPS at " + c.URL, true, func(ctx context.Context) (string, error) { return reach(ctx, &http.Transport{}, c.URL) }},
		check{"HTTP/3 at " + c.URL, true, func(ctx context.Context) (string, error) {
			defer h3.Close()
			says, err := reach(ctx, h3, c.URL)
			if err != nil {
				err = fmt.Errorf("%w. FoxTerm uses HTTPS then. Open the port for UDP too", err)
			}
			return says, err
		}},
	)
}

// clock compares with the login provider, because a wrong clock looks like many other problems.
func clock(ctx context.Context, c config.API) (string, error) {
	address := c.Login.Issuer
	if c.Login.Kind == "github" {
		address = "https://github.com"
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodHead, address, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	at, err := http.ParseTime(res.Header.Get("Date"))
	if err != nil {
		return ", but the login provider does not say what time it is", nil
	}
	if d := time.Since(at).Abs(); d > maxClock {
		return "", fmt.Errorf("it differs from the one of the login provider by %v. Set the clock of this computer", d.Round(time.Second))
	}
	return "", nil
}

func reach(ctx context.Context, way http.RoundTripper, address string) (string, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address+api.PathServer, nil)
	if err != nil {
		return "", err
	}
	res, err := way.RoundTrip(r)
	if err != nil {
		var unknown *tls.CertificateVerificationError
		if errors.As(err, &unknown) {
			return "", fmt.Errorf("computers do not trust the certificate: %w", err)
		}
		return "", err
	}
	defer res.Body.Close()
	var s api.Server
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&s); err != nil || len(s.Versions) == 0 {
		u, _ := url.Parse(address)
		return "", fmt.Errorf("something else answers at %s", u.Host)
	}
	if res.TLS == nil || len(res.TLS.PeerCertificates) == 0 {
		return "", nil
	}
	until := res.TLS.PeerCertificates[0].NotAfter
	if time.Until(until) < renewAt {
		return "", fmt.Errorf("the certificate ends on %s", until.Format(time.DateOnly))
	}
	return ", with a certificate until " + until.Format(time.DateOnly), nil
}
