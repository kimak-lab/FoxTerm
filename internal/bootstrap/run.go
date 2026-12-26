// Package bootstrap puts the parts of FoxTerm together, and runs what the arguments ask for. It is the only package
// that knows all layers, and has no other logic.
package bootstrap

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"time"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/connect"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/browser"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/socket"
)

// DevVersion is the version of a build that never updates itself.
const DevVersion = "dev"

// Build is what is compiled into the program.
type Build struct {
	Version string
	// Assets has the built page.
	Assets fs.FS
	Icon   []byte
	// ReleaseKey is the public key that updates are signed with.
	ReleaseKey []byte
}

// Run does what the arguments ask for. Without any, it opens the app.
func Run(args []string, build Build) error {
	switch {
	case len(args) == 0:
		return runApp(build)
	case len(args) == 1 && args[0] == "mcp":
		return runMCP(build.Version)
	case len(args) == 1 && args[0] == "connect":
		return runConnect()
	case len(args) == 1 && args[0] == "hook":
		return runHook(os.Getenv(procenv.HookSocketEnv), os.Getenv(procenv.HookIDEnv))
	case len(args) == 3 && args[0] == "hook":
		return runHook(args[1], args[2])
	case len(args) > 0 && args[0] == browser.ProxyCommand:
		// What an AI CLI runs for the browser tools of a session. It never opens the app.
		return browser.RunProxy(args[1:], os.Stdin, os.Stdout, os.Stderr)
	case toastStart(runtime.GOOS, args):
		return runApp(build)
	default:
		return errors.New("usage: foxterm [mcp]")
	}
}

// toastStart reports whether Windows started the app because the user clicked a notification after the
// app had quit: COM adds -Embedding to the command that Wails registers, "<exe>" %1. The arguments come
// from outside the app, so they are never read further: they only mean to open it.
func toastStart(goos string, args []string) bool {
	return goos == "windows" && len(args) > 0 && args[len(args)-1] == "-Embedding"
}

// runHook passes an event of an AI CLI on to the app.
func runHook(socket, id string) error {
	e, err := session.ParseHook(os.Stdin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return control.NewClient(socket).Hook(ctx, id, e)
}

// runConnect is what another computer with FoxTerm runs over ssh. It never opens the app.
func runConnect() error {
	address, remote, err := socket.Find()
	if err != nil {
		return err
	}
	return connect.Run(os.Stdin, os.Stdout, connect.Options{
		App: address, Remote: remote, SSH: os.Getenv("SSH_CONNECTION"),
		Child: procenv.InChild(), Pids: procenv.Ancestors(),
	})
}
