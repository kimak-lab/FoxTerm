// Command foxterm-server lets the people of an organization know each other's computers in FoxTerm.
//
// Copyright (C) 2026 the FoxTerm authors. This program is free software under the GNU Affero General Public License,
// version 3. It comes without any warranty. See the file LICENSE.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"foxterm/protocol/api"
	"foxterm/server/internal/config"
	"foxterm/server/internal/doctor"
	"foxterm/server/internal/httpapi"
	"foxterm/server/internal/login"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
	"foxterm/server/internal/web"
)

// version is set by release builds.
var version = "dev"

const usage = `foxterm-server COMMAND

  api       answer FoxTerm
  relay     connect computers over the internet, without reading what they send
  signer    keep the keys of the organizations, and sign for the API
  migrate   set up the database, or bring it to this version
  doctor    check the settings and everything that the server needs
  version   show the version

  backup > FILE         write a backup of the database
  restore < FILE        put it into an empty database
  backup-keys > FILE    write a backup of the keys of the organizations, which stay encrypted
  restore-keys < FILE   put them back, without replacing any

  new-key ORG > FILE         give an organization a new key, which its members accept by themselves
  new-key ORG leaked > FILE  the same, if somebody else may have the old one: everybody has to accept the new one
  show-key ORG > FILE        write the last answer of new-key again
  set-key < FILE             tell the database about the new key

The settings are environment variables. A command that misses some says which.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	leaked := len(args) == 3 && args[2] == "leaked"
	if key := len(args) > 0 && (args[0] == "new-key" || args[0] == "show-key"); len(args) != 1 && !key || key && len(args) != 2 && (!leaked || args[0] != "new-key") {
		return errors.New(usage)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	switch args[0] {
	case "api":
		return runAPI(ctx, log)
	case "relay":
		return runRelay(ctx, log)
	case "signer":
		c, err := config.ReadSigner(os.Getenv)
		if err != nil {
			return err
		}
		keys, err := signer.OpenKeys(c.Keys, c.Secret)
		if err != nil {
			return err
		}
		log.Info("the signer is ready", "socket", c.Socket, "version", version)
		return signer.NewServer(keys, log).Serve(ctx, c.Socket)
	case "migrate":
		c, err := config.ReadMigrate(os.Getenv)
		if err != nil {
			return err
		}
		from, to, err := store.Migrate(ctx, c.Owner, c.API)
		if err != nil {
			return err
		}
		log.Info("the database is ready", "from", from, "to", to)
		return nil
	case "backup":
		c, err := config.ReadMigrate(os.Getenv)
		if err != nil {
			return err
		}
		return output(func(w io.Writer) error { return store.Backup(ctx, c.Owner, w) })
	case "restore":
		c, err := config.ReadMigrate(os.Getenv)
		if err != nil {
			return err
		}
		at, err := store.Restore(ctx, c.Owner, c.API, os.Stdin)
		if err != nil {
			return err
		}
		log.Info("the backup is restored. An Owner of each organization has to look at its members now, and then an operator has to confirm the Owners: whoever was removed after the backup is back", "made", at)
		return nil
	case "backup-keys", "restore-keys":
		c, err := config.ReadSigner(os.Getenv)
		if err != nil {
			return err
		}
		if args[0] == "backup-keys" {
			return output(func(w io.Writer) error { return signer.BackupKeys(c.Keys, c.Secret, w) })
		}
		n, err := signer.RestoreKeys(c.Keys, c.Secret, os.Stdin)
		if err != nil {
			return err
		}
		log.Info("the keys are restored. Start the signer again", "keys", n)
		return nil
	case "new-key", "show-key":
		c, err := config.ReadSigner(os.Getenv)
		if err != nil {
			return err
		}
		if _, err := os.Stat(c.Socket); err == nil && args[0] == "new-key" && signer.NewClient(c.Socket).Health(ctx) == nil {
			return errors.New("the signer runs, and would go on with the old key: stop it and the API first")
		}
		keys, err := signer.OpenKeys(c.Keys, c.Secret)
		if err != nil {
			return err
		}
		return output(func(w io.Writer) error {
			next, err := keys.Current(args[1])
			if args[0] == "new-key" {
				next, err = keys.Replace(args[1], leaked, time.Now())
			}
			if err != nil {
				return err
			}
			return json.NewEncoder(w).Encode(next)
		})
	case "set-key":
		c, err := config.ReadMigrate(os.Getenv)
		if err != nil {
			return err
		}
		var next signer.NewKey
		if err := json.NewDecoder(os.Stdin).Decode(&next); err != nil {
			return fmt.Errorf("this is not an answer of new-key: %w", err)
		}
		if err := store.SetKey(ctx, c.Owner, next.Org, next.Root, next.Statement); err != nil {
			return err
		}
		log.Info("the database has the new key", "org", next.Org, "accepted by itself", len(next.Statement) > 0)
		return nil
	case "doctor":
		c, err := config.ReadAPI(os.Getenv)
		if err != nil {
			return fmt.Errorf("The settings are not complete:\n%w", err)
		}
		fmt.Printf("FoxTerm Server %s, %s\n", version, c.URL)
		return doctor.Run(ctx, c, os.Stdout)
	case "version":
		fmt.Println(version)
		return nil
	}
	return errors.New(usage)
}

// output refuses to write a backup into the window of a terminal.
func output(fn func(io.Writer) error) error {
	if info, err := os.Stdout.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Stdout.Name() != os.DevNull {
		return errors.New("write this to a file: add > FILE")
	}
	return fn(os.Stdout)
}

func runAPI(ctx context.Context, log *slog.Logger) error {
	c, err := config.ReadAPI(os.Getenv)
	if err != nil {
		return err
	}
	s, err := store.Open(ctx, c.Database)
	if err != nil {
		return err
	}
	defer s.Close()
	provider := login.NewProvider(c.Login, c.URL)
	service := orgs.New(s, signer.NewClient(c.Signer), c.URL, provider.Name(), orgs.Relay{URL: c.Relay.URL, Secret: relay.Secret(c.Relay.Secret), Monthly: c.Relay.Monthly, NoScreens: c.Relay.NoScreens})
	service.SetWikiSize(c.WikiSize)
	service.SetBoardSize(c.BoardSize)
	service.SetBotSize(c.BotSize)
	go service.Run(ctx)
	go service.EmptyWikiTrash(ctx, func(err error) { log.Error("cannot empty the trash of a wiki", "error", err) })
	go service.EmptyBoardTrash(ctx, func(err error) { log.Error("cannot empty the trash of a board", "error", err) })
	go service.ForgetBots(ctx, func(err error) { log.Error("cannot remove the bots of people who have left", "error", err) })
	go service.Forget(ctx, c.LogDays, func(err error) { log.Error("cannot remove old entries of the log", "error", err) })
	pages, err := login.NewPages(provider, login.About{Server: c.URL, Release: version, Source: c.Source}, log)
	if err != nil {
		return err
	}
	code, err := service.NewClaimCode(ctx)
	if err != nil {
		return err
	}
	if code != "" {
		log.Info("This server has no operator yet. Sign in to it in FoxTerm, and enter this code there", "code", code)
	}
	var forRelay http.Handler
	if c.Relay.URL != "" {
		forRelay = relay.Answer(relay.Secret(c.Relay.Secret), service.CheckRelay, func(err error) { log.Error("cannot answer the relay", "error", err) })
		if c.Relay.Socket != "" {
			stop, err := onSocket(c.Relay.Socket, forRelay)
			if err != nil {
				return err
			}
			defer stop()
		}
	}
	o := webOptions(c, httpapi.New(httpapi.Options{
		URL: c.URL, Proxies: c.Proxies, Orgs: service, Pages: pages, Log: log,
		Info:  api.Server{Versions: []int{api.Version}, Release: version, Source: c.Source, Provider: provider.Name(), Relay: c.Relay.URL != "", Wiki: true, Boards: true},
		Relay: forRelay,
		Ready: func(r *http.Request) error { return s.Ping(r.Context()) },
	}))
	w, err := web.Listen(o)
	if err != nil {
		return err
	}
	if c.Local() && len(c.Proxies) == 0 && c.CertFile == "" {
		log.Warn("this server has no HTTPS, because its address is only for this computer. Do not open its port to others")
	}
	log.Info("the server is ready", "url", c.URL, "listen", w.Addr().String(), "version", version)
	return w.Serve(ctx)
}

func webOptions(c config.API, h http.Handler) web.Options {
	o := web.Options{URL: c.URL, Listen: c.Listen, CertFile: c.CertFile, KeyFile: c.KeyFile, Handler: h}
	if c.Auto {
		o.ACMEDirectory, o.TLSDir = c.ACMEDirectory, c.TLSDir
	}
	return o
}

// onSocket answers the relay on the same computer, which may not reach the address that everybody else uses.
func onSocket(path string, h http.Handler) (stop func(), err error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("FOXTERM_RELAY_SOCKET: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, err
	}
	s := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second}
	go func() { _ = s.Serve(l) }()
	return func() { s.Close() }, nil
}

func runRelay(ctx context.Context, log *slog.Logger) error {
	c, err := config.ReadRelay(os.Getenv)
	if err != nil {
		return err
	}
	secret := relay.Secret(c.Secret)
	r := relay.New(relay.Options{URL: c.Web.URL, Secret: secret, Proxies: c.Web.Proxies, Ask: relay.Asker(c.Ask, secret), Rate: c.Rate, Log: log})
	w, err := web.Listen(webOptions(c.Web, r))
	if err != nil {
		return err
	}
	go r.Run(ctx)
	log.Info("the relay is ready", "url", c.Web.URL, "listen", w.Addr().String(), "api", c.Ask, "version", version)
	return w.Serve(ctx)
}
