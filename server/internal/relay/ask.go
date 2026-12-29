package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// maxAnswer is far more than the largest list needs.
const maxAnswer = 4 << 20

// Asker returns what asks the API at an address, which is https://…, or unix:PATH on the same computer.
func Asker(address string, secret Secret) func(context.Context, Check) (Checked, error) {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 2, IdleConnTimeout: time.Minute}
	if path, ok := strings.CutPrefix(address, "unix:"); ok {
		address = "http://api"
		t.Proxy = nil
		t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		}
	}
	c := &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(ctx context.Context, ask Check) (out Checked, err error) {
		body, err := json.Marshal(ask)
		if err != nil {
			return out, err
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, address+PathCheck, bytes.NewReader(body))
		if err != nil {
			return out, err
		}
		r.Header.Set("Authorization", "Bearer "+secret.token())
		res, err := c.Do(r)
		if err != nil {
			return out, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return out, fmt.Errorf("the API says %s. FOXTERM_RELAY_SECRET must be the same for both", res.Status)
		}
		return out, json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&out)
	}
}

// Answer is the handler of the API for PathCheck.
func Answer(secret Secret, check func(context.Context, Check) (Checked, error), failed func(error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !secret.IsRelay(r.Header.Get("Authorization")) {
			http.NotFound(w, r)
			return
		}
		var ask Check
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAnswer)).Decode(&ask); err != nil {
			http.Error(w, "The request makes no sense.", http.StatusBadRequest)
			return
		}
		out, err := check(r.Context(), ask)
		if err != nil {
			failed(err)
			http.Error(w, "The server has a problem.", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}
}
