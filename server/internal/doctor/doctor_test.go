package doctor

import (
	"bytes"
	"strings"
	"testing"

	"foxterm/server/internal/config"
	"foxterm/server/internal/testdb"
	"foxterm/server/internal/testkit"
)

func TestMain(m *testing.M) { testdb.Main(m) }

func TestDoctor(t *testing.T) {
	s := testkit.NewServer(t)
	c := config.API{URL: s.URL, Database: s.API, Signer: s.Socket, Login: s.Provider.Config()}
	c.Login.ClientSecret = "hunter2"
	var b bytes.Buffer
	if err := Run(t.Context(), c, &b); err != nil {
		t.Error(err, b.String())
	}
	for _, want := range []string{"ok       database", "ok       signer", "ok       login provider, which must send people back to " + s.URL + "/callback", "ok       clock", "ok       address " + s.URL + ", which answers"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q is not in:\n%s", want, b.String())
		}
	}
	c.URL = "https://127.0.0.1:1"
	b.Reset()
	if err := Run(t.Context(), c, &b); err != nil || !strings.Contains(b.String(), "look     HTTPS") || !strings.Contains(b.String(), "look     HTTP/3") {
		t.Error(err, b.String())
	}
	c.URL, c.Database = "http://127.0.0.1:1", s.Owner
	c.Signer += "x"
	c.Login.Issuer = "http://127.0.0.1:1"
	b.Reset()
	if err := Run(t.Context(), c, &b); err == nil || strings.Count(b.String(), "problem") != 4 {
		t.Error(err, b.String())
	}
	if strings.Contains(b.String(), "hunter2") || strings.Contains(b.String(), "postgres:test") {
		t.Error("it shows a secret:", b.String())
	}
}
