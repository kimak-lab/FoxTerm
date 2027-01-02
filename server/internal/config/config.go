// Package config reads the settings of the server from environment variables.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Source is where the code of this program is, unless whoever has changed it says otherwise.
const Source = "https://github.com/kimak-lab/FoxTerm/tree/main/server"

// API is for the process that answers the app.
type API struct {
	URL    string // without a slash at the end
	Listen string
	// CertFile and KeyFile are empty behind a proxy, which speaks HTTPS for us.
	CertFile, KeyFile string
	// Auto gets a certificate from ACMEDirectory, and keeps it in TLSDir.
	Auto                  bool
	ACMEDirectory, TLSDir string
	// Proxies may say in X-Forwarded-For who a request comes from.
	Proxies  []netip.Prefix
	Database string
	Signer   string
	Source   string
	Login    Login
	Relay    Relay
	// LogDays is how long the log of an organization is kept, or 0 to keep all of it.
	LogDays int
	// WikiSize is how many bytes the wiki of an organization can have, with all its revisions, or 0.
	WikiSize int64
	// BoardSize is the same for its boards, with images and everything that was changed.
	BoardSize int64
	// BotSize is how many bytes the bots of a person can have, with their chats, or 0.
	BotSize int64
}

// Local reports whether only the computer with the server can use it, so that it needs no certificate. The address says so,
// see secure.
func (c API) Local() bool { return strings.HasPrefix(c.URL, "http://") }

// Relay is for connections over the internet. Without a URL, there are none.
type Relay struct {
	URL, Secret string
	// Socket is where the API answers the relay on the same computer, or empty.
	Socket string
	// Monthly is how many bytes an organization may use in a month, or 0.
	Monthly int64
	// NoScreens keeps the screens of computers off the relay.
	NoScreens bool
}

// RelayProcess is for the relay itself. Its Web has nothing but what is needed to answer.
type RelayProcess struct {
	Web    API
	Secret string
	// Ask is the address of the API, https://… or unix:PATH.
	Ask string
	// Rate is how many bytes an organization may send in a second, or 0.
	Rate int64
}

// Login is who people sign in with. Kind is "oidc" or "github".
type Login struct{ Kind, Issuer, ClientID, ClientSecret string }

// Signer is for the process that has the keys of the organizations.
type Signer struct{ Socket, Keys, Secret string }

// Migrate is for setting up the database. Owner has the tables, and API is the address that the API will use.
type Migrate struct{ Owner, API string }

const (
	defaultSocket = "/run/foxterm/signer.sock"
	defaultKeys   = "/var/lib/foxterm/keys"
	defaultTLS    = "/var/lib/foxterm/tls"
	minSecret     = 32
)

// reader collects everything that is wrong, so that nobody has to start the server once for each mistake.
type reader struct {
	env  func(string) string
	errs []error
}

func (r *reader) fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

func (r *reader) get(name, fallback string) string {
	if v := strings.TrimSpace(r.env(name)); v != "" {
		return v
	}
	return fallback
}

func (r *reader) need(name, what string) string {
	v := r.get(name, "")
	if v == "" {
		r.fail("%s is not set: %s", name, what)
	}
	return v
}

// secret can also come from a file, such as a secret of Docker, so that it is not in the environment.
func (r *reader) secret(name, what string) string {
	v, file := r.get(name, ""), r.get(name+"_FILE", "")
	switch {
	case v != "" && file != "":
		r.fail("%s and %s_FILE are both set: use one of them", name, name)
	case file != "":
		body, err := os.ReadFile(file)
		if err != nil {
			r.fail("%s_FILE: %v", name, err)
			return ""
		}
		if v = strings.TrimSpace(string(body)); v == "" {
			r.fail("%s_FILE: %s is empty", name, file)
		}
	case v == "":
		r.fail("%s or %s_FILE is not set: %s", name, name, what)
	}
	return v
}

func (r *reader) err() error { return errors.Join(r.errs...) }

// secure says whether an address is safe to use: https, or a test on this computer.
func secure(u *url.URL) bool {
	if u.Scheme == "http" {
		ip, err := netip.ParseAddr(u.Hostname())
		return u.Hostname() == "localhost" || err == nil && ip.IsLoopback()
	}
	return u.Scheme == "https"
}

// address complains about one that computers cannot use.
func (r *reader) address(name, v string) {
	if v == "" {
		return
	}
	if u, err := url.Parse(v); err != nil || u.Host == "" || !secure(u) || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		r.fail("%s must be an address such as https://foxterm.example.com, without a path: %q", name, v)
	}
}

func (r *reader) number(name string, fallback int64) int64 {
	v := r.get(name, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n < 0 {
		r.fail("%s must be a whole number, or 0 for no limit: %q", name, v)
	}
	return n
}

func (r *reader) relaySecret() string {
	v := r.secret("FOXTERM_RELAY_SECRET", "what the API and the relay know each other by. Make one with: openssl rand -hex 32")
	if v != "" && len(v) < minSecret {
		r.fail("FOXTERM_RELAY_SECRET is too short. Make one with: openssl rand -hex 32")
	}
	return v
}

// web reads what is needed to answer at an address.
func (r *reader) web(name, what string) API {
	c := API{
		URL:      strings.TrimSuffix(r.need(name, what), "/"),
		Listen:   r.get("FOXTERM_LISTEN", ":443"),
		CertFile: r.get("FOXTERM_TLS_CERT", ""), KeyFile: r.get("FOXTERM_TLS_KEY", ""),
		ACMEDirectory: r.get("FOXTERM_ACME_DIRECTORY", "https://acme-v02.api.letsencrypt.org/directory"), TLSDir: r.get("FOXTERM_TLS_DIR", defaultTLS),
	}
	r.address(name, c.URL)
	for p := range strings.FieldsFuncSeq(r.get("FOXTERM_PROXIES", ""), func(c rune) bool { return c == ',' || c == ' ' }) {
		prefix, err := netip.ParsePrefix(p)
		if ip, err2 := netip.ParseAddr(p); err != nil && err2 == nil {
			prefix, err = netip.PrefixFrom(ip, ip.BitLen()), nil
		}
		if err != nil {
			r.fail("FOXTERM_PROXIES has something that is not an address or a network such as 172.16.0.0/12: %q", p)
		}
		c.Proxies = append(c.Proxies, prefix)
	}
	switch v := r.get("FOXTERM_TLS", ""); v {
	case "", "auto":
		c.Auto = v == "auto"
	default:
		r.fail("FOXTERM_TLS can only be auto, or not set: %q", v)
	}
	switch {
	case c.Auto && (c.CertFile != "" || c.KeyFile != ""):
		r.fail("Set either FOXTERM_TLS=auto or FOXTERM_TLS_CERT and FOXTERM_TLS_KEY")
	case (c.CertFile == "") != (c.KeyFile == ""):
		r.fail("FOXTERM_TLS_CERT and FOXTERM_TLS_KEY belong together: set both")
	case c.CertFile == "" && !c.Auto && len(c.Proxies) == 0 && !c.Local():
		r.fail("Set FOXTERM_TLS=auto to get a certificate from Let's Encrypt, or FOXTERM_TLS_CERT and FOXTERM_TLS_KEY to the files of a certificate. Behind a reverse proxy, set FOXTERM_PROXIES to its address instead")
	}
	return c
}

func ReadAPI(env func(string) string) (API, error) {
	r := &reader{env: env}
	c := r.web("FOXTERM_URL", "the address of this server, such as https://foxterm.example.com")
	c.Signer, c.Source = r.get("FOXTERM_SIGNER", defaultSocket), r.get("FOXTERM_SOURCE_URL", Source)
	if u, err := url.Parse(c.Source); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		r.fail("FOXTERM_SOURCE_URL is not the address of a web page: %q", c.Source)
	}
	c.Database = r.secret("FOXTERM_DATABASE", "the address of PostgreSQL for the API, such as postgres://foxterm_api:PASSWORD@db/foxterm")
	c.Login = r.login()
	c.LogDays = int(r.number("FOXTERM_LOG_DAYS", 90))
	c.WikiSize = r.number("FOXTERM_WIKI_MB", 500) * 1e6
	c.BoardSize = r.number("FOXTERM_BOARD_MB", 1000) * 1e6
	c.BotSize = r.number("FOXTERM_BOTS_MB", 200) * 1e6
	if c.Relay.URL = strings.TrimSuffix(r.get("FOXTERM_RELAY_URL", ""), "/"); c.Relay.URL != "" {
		r.address("FOXTERM_RELAY_URL", c.Relay.URL)
		if c.Relay.URL == c.URL {
			r.fail("FOXTERM_RELAY_URL must be another address than FOXTERM_URL, for example with another port")
		}
		c.Relay.Secret = r.relaySecret()
		c.Relay.Socket = r.get("FOXTERM_RELAY_SOCKET", "")
		c.Relay.Monthly = r.number("FOXTERM_RELAY_MONTHLY_GB", 0) * 1e9
		switch v := r.get("FOXTERM_RELAY_SCREENS", "on"); v {
		case "on", "off":
			c.Relay.NoScreens = v == "off"
		default:
			r.fail("FOXTERM_RELAY_SCREENS can only be on or off: %q", v)
		}
	}
	return c, r.err()
}

func (r *reader) login() Login {
	if id := r.get("FOXTERM_GITHUB_CLIENT_ID", ""); id != "" {
		if r.get("FOXTERM_OIDC_ISSUER", "") != "" {
			r.fail("Set up either FOXTERM_GITHUB_CLIENT_ID or FOXTERM_OIDC_ISSUER: a server has one way to sign in")
		}
		return Login{Kind: "github", ClientID: id, ClientSecret: r.secret("FOXTERM_GITHUB_CLIENT_SECRET", "the secret of the OAuth app at GitHub")}
	}
	l := Login{
		Kind:         "oidc",
		Issuer:       r.need("FOXTERM_OIDC_ISSUER", "the provider that people sign in with, such as https://accounts.google.com. For GitHub, set FOXTERM_GITHUB_CLIENT_ID instead"),
		ClientID:     r.need("FOXTERM_OIDC_CLIENT_ID", "what the provider has called this server"),
		ClientSecret: r.secret("FOXTERM_OIDC_CLIENT_SECRET", "what the provider has given you for this server"),
	}
	if u, err := url.Parse(l.Issuer); l.Issuer != "" && (err != nil || u.Host == "" || !secure(u)) {
		r.fail("FOXTERM_OIDC_ISSUER must be an address with https: %q", l.Issuer)
	}
	return l
}

func ReadRelay(env func(string) string) (RelayProcess, error) {
	r := &reader{env: env}
	c := RelayProcess{Web: r.web("FOXTERM_RELAY_URL", "the address of the relay, such as https://foxterm.example.com:8443"), Secret: r.relaySecret()}
	if c.Ask = strings.TrimSuffix(r.get("FOXTERM_RELAY_API", r.get("FOXTERM_URL", "")), "/"); c.Ask == "" {
		r.fail("FOXTERM_RELAY_API is not set: the address of the API, such as https://foxterm.example.com")
	} else if !strings.HasPrefix(c.Ask, "unix:/") {
		r.address("FOXTERM_RELAY_API", c.Ask)
	}
	c.Rate = r.number("FOXTERM_RELAY_MBIT", 50) * 1e6 / 8
	return c, r.err()
}

func ReadSigner(env func(string) string) (Signer, error) {
	r := &reader{env: env}
	c := Signer{
		Socket: r.get("FOXTERM_SIGNER", defaultSocket),
		Keys:   r.get("FOXTERM_KEYS", defaultKeys),
		Secret: r.secret("FOXTERM_KEYS_SECRET", "what the keys of the organizations are encrypted with. Make one with: openssl rand -base64 32"),
	}
	if c.Secret != "" && len(c.Secret) < minSecret {
		r.fail("FOXTERM_KEYS_SECRET is too short. Make one with: openssl rand -base64 32")
	}
	return c, r.err()
}

func ReadMigrate(env func(string) string) (Migrate, error) {
	r := &reader{env: env}
	c := Migrate{
		Owner: r.secret("FOXTERM_DATABASE_OWNER", "the address of PostgreSQL for whoever has the tables, such as postgres://postgres:PASSWORD@db/foxterm"),
		API:   r.secret("FOXTERM_DATABASE", "the address of PostgreSQL for the API. Its role is made if there is none"),
	}
	return c, r.err()
}
