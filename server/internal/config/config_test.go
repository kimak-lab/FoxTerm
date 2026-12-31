package config

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestReadAPI(t *testing.T) {
	good := map[string]string{
		"FOXTERM_URL": "https://foxterm.example.com/", "FOXTERM_TLS_CERT": "a", "FOXTERM_TLS_KEY": "b", "FOXTERM_DATABASE": "postgres://x",
		"FOXTERM_OIDC_ISSUER": "https://login.example.com", "FOXTERM_OIDC_CLIENT_ID": "id", "FOXTERM_OIDC_CLIENT_SECRET": "secret",
	}
	c, err := ReadAPI(env(good))
	if err != nil || c.URL != "https://foxterm.example.com" || c.Listen != ":443" || c.Source != Source || c.Login.Kind != "oidc" || c.LogDays != 90 || c.WikiSize != 500e6 {
		t.Fatalf("%+v, %v", c, err)
	}
	for name, x := range map[string]struct {
		set  map[string]string
		says string // empty if it is good
	}{
		"proxy":               {map[string]string{"FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": "", "FOXTERM_PROXIES": "172.16.0.0/12, 127.0.0.1"}, ""},
		"this computer":       {map[string]string{"FOXTERM_URL": "http://127.0.0.1:8080"}, ""},
		"this computer only":  {map[string]string{"FOXTERM_URL": "http://localhost:8080", "FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": ""}, ""},
		"a name like it":      {map[string]string{"FOXTERM_URL": "http://localhost.example.com", "FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": ""}, "FOXTERM_URL"},
		"another computer":    {map[string]string{"FOXTERM_URL": "http://192.168.1.2", "FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": ""}, "FOXTERM_URL"},
		"this one with https": {map[string]string{"FOXTERM_URL": "https://localhost", "FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": ""}, "reverse proxy"},
		"github":              {map[string]string{"FOXTERM_OIDC_ISSUER": "", "FOXTERM_GITHUB_CLIENT_ID": "x", "FOXTERM_GITHUB_CLIENT_SECRET": "x"}, ""},
		"not secure":          {map[string]string{"FOXTERM_URL": "http://foxterm.example.com"}, "FOXTERM_URL"},
		"path":                {map[string]string{"FOXTERM_URL": "https://example.com/foxterm"}, "without a path"},
		"no TLS":              {map[string]string{"FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": ""}, "reverse proxy"},
		"automatic":           {map[string]string{"FOXTERM_TLS_CERT": "", "FOXTERM_TLS_KEY": "", "FOXTERM_TLS": "auto"}, ""},
		"automatic and files": {map[string]string{"FOXTERM_TLS": "auto"}, "either"},
		"half of TLS":         {map[string]string{"FOXTERM_TLS_KEY": ""}, "belong together"},
		"bad proxy":           {map[string]string{"FOXTERM_PROXIES": "nginx"}, "FOXTERM_PROXIES"},
		"no database":         {map[string]string{"FOXTERM_DATABASE": ""}, "FOXTERM_DATABASE"},
		"both ways":           {map[string]string{"FOXTERM_GITHUB_CLIENT_ID": "x", "FOXTERM_GITHUB_CLIENT_SECRET": "x"}, "either"},
		"issuer not secure":   {map[string]string{"FOXTERM_OIDC_ISSUER": "http://login.example.com"}, "FOXTERM_OIDC_ISSUER"},
		"script as the code":  {map[string]string{"FOXTERM_SOURCE_URL": "javascript:alert(1)"}, "FOXTERM_SOURCE_URL"},
		"log for ever":        {map[string]string{"FOXTERM_LOG_DAYS": "0"}, ""},
		"log of no time":      {map[string]string{"FOXTERM_LOG_DAYS": "-1"}, "FOXTERM_LOG_DAYS"},
		"secret twice":        {map[string]string{"FOXTERM_DATABASE_FILE": "/x"}, "both set"},
	} {
		m := maps.Clone(good)
		maps.Copy(m, x.set)
		_, err := ReadAPI(env(m))
		if x.says == "" && err != nil || x.says != "" && (err == nil || !strings.Contains(err.Error(), x.says)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// All mistakes at once, and no secret in the message.
	_, err = ReadAPI(env(map[string]string{"FOXTERM_OIDC_CLIENT_SECRET": "hunter2"}))
	for _, name := range []string{"FOXTERM_URL", "FOXTERM_TLS_CERT", "FOXTERM_DATABASE", "FOXTERM_OIDC_ISSUER", "FOXTERM_OIDC_CLIENT_ID"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("%s is not in: %v", name, err)
		}
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Error("the message has the secret")
	}
}

func TestSecretFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 40)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := ReadSigner(env(map[string]string{"FOXTERM_KEYS_SECRET_FILE": file})); err != nil || len(c.Secret) != 40 {
		t.Error(c, err)
	}
	for _, m := range []map[string]string{{"FOXTERM_KEYS_SECRET_FILE": file + "x"}, {"FOXTERM_KEYS_SECRET": "short"}, {}} {
		if _, err := ReadSigner(env(m)); err == nil {
			t.Errorf("%v: accepted", m)
		}
	}
	if _, err := ReadMigrate(env(map[string]string{"FOXTERM_DATABASE": "x"})); err == nil || !strings.Contains(err.Error(), "FOXTERM_DATABASE_OWNER") {
		t.Error(err)
	}
}
