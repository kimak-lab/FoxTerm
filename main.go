// Command foxterm is a desktop app for interactive AI CLI sessions,
// and the MCP server that controls them.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/browser"
	"foxterm/internal/control"
	"foxterm/internal/mcpserver"
	"foxterm/internal/remote/client"
	"foxterm/internal/remote/connect"
	"foxterm/internal/session"
)

// version is set by release builds. A development build never updates itself.
var version = devVersion

const devVersion = "dev"

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/logo.png
var icon []byte

//go:embed build/release.pub
var releaseKey []byte

func main() {
	log.SetFlags(0)
	log.SetPrefix("foxterm: ")
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 0:
		err = runApp()
	case len(args) == 1 && args[0] == "mcp":
		err = runMCP()
	case len(args) == 1 && args[0] == "connect":
		err = runConnect()
	case len(args) == 1 && args[0] == "hook":
		err = runHook(os.Getenv(session.HookSocketEnv), os.Getenv(session.HookIDEnv))
	case len(args) == 3 && args[0] == "hook":
		err = runHook(args[1], args[2])
	case len(args) > 0 && args[0] == browser.ProxyCommand:
		// What an AI CLI runs for the browser tools of a session. It never opens the app.
		err = browser.RunProxy(args[1:], os.Stdin, os.Stdout, os.Stderr)
	case toastStart(runtime.GOOS, args):
		err = runApp()
	default:
		err = errors.New("usage: foxterm [mcp]")
	}
	if err != nil {
		log.Fatal(err)
	}
}

// toastStart reports whether Windows started the app because the user clicked a notification after the
// app had quit: COM adds -Embedding to the command that Wails registers, "<exe>" %1. The arguments come
// from outside the app, so they are never read further: they only mean to open it.
func toastStart(goos string, args []string) bool {
	return goos == "windows" && len(args) > 0 && args[len(args)-1] == "-Embedding"
}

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
	socket, remote, err := control.FindSockets()
	if err != nil {
		return err
	}
	return connect.Run(os.Stdin, os.Stdout, connect.Options{
		App: socket, Remote: remote, SSH: os.Getenv("SSH_CONNECTION"),
		Child: session.InChild(), Pids: session.Ancestors(),
	})
}

func runMCP() error {
	socket, err := control.SocketPath()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	app := control.NewClient(socket)
	launch := func(ctx context.Context) error { return launchApp(ctx, app, filepath.Dir(socket)) }
	child := session.InChild()
	if !child {
		ask, cancel := context.WithTimeout(ctx, 2*time.Second)
		child = app.InChild(ask, session.Ancestors())
		cancel()
	}
	server := mcpserver.New(version, app, launch, child, !child && hasComputers())
	return server.Run(ctx, &mcp.StdioTransport{})
}

// hasComputers reports whether the user has added another computer. This only reads the list, and
// creates nothing.
func hasComputers() bool {
	store, err := control.StorePath()
	if err != nil {
		return false
	}
	hosts, err := client.OpenHosts(remoteFolder(store))
	return err == nil && len(hosts.List()) > 0
}

// remoteFolder has what remote access needs, next to the list of projects.
func remoteFolder(store string) string { return filepath.Join(filepath.Dir(store), "remote") }

// launchApp opens the app if it is not running yet, detached from this MCP process.
func launchApp(ctx context.Context, c *control.Client, dir string) error {
	if _, err := c.List(ctx); !errors.Is(err, control.ErrNotRunning) {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logPath := filepath.Join(dir, "app.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd, err := startDetached(exe, logFile)
	if err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		select {
		case err := <-exited:
			// Exit code 0 means another instance was already running.
			if err != nil {
				return fmt.Errorf("The app failed to open (%w). See %s", err, logPath)
			}
			exited = nil
		case <-ctx.Done():
			return fmt.Errorf("The app did not become ready in time. See %s", logPath)
		case <-time.After(100 * time.Millisecond):
		}
		if _, err := c.List(ctx); err == nil {
			return nil
		}
	}
}
