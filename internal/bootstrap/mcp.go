package bootstrap

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/mcpserver"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/settings"
	"foxterm/internal/infra/socket"
)

// runMCP is the MCP server that agents use.
func runMCP(version string) error {
	address, err := socket.Path()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	app := control.NewClient(address)
	launch := func(ctx context.Context) error { return launchApp(ctx, app, filepath.Dir(address)) }
	ask, done := context.WithTimeout(ctx, 2*time.Second)
	child, bot := app.Inside(ask, procenv.Ancestors())
	done()
	child = child || procenv.InChild()
	limited := limitedTools(child, bot)
	folder, _ := os.Getwd()
	process := rand.Text()
	app.As(func() control.Caller {
		return control.Caller{Pids: procenv.Ancestors(), Child: child, Folder: folder, Process: process}
	})
	tools := toolChoices{path: settingsPath()}
	tools.changed()
	server := mcpserver.New(version, app, launch, limited, !limited && hasComputers(), tools.chosen.On)
	go tools.follow(ctx, server)
	err = server.Run(ctx, &mcp.StdioTransport{})
	// Nobody waits for what the user decides anymore.
	last, finished := context.WithTimeout(context.Background(), 2*time.Second)
	defer finished()
	_ = app.LeaveWiki(last)
	return err
}

// limitedTools reports whether an agent in the app only gets the wiki and messages. A bot is there to control the terminals, so
// it gets what an agent outside of the app gets. The sessions that it opens are limited like all others, so they cannot go on
// opening more.
func limitedTools(child, bot bool) bool { return child && !bot }

// toolChoices follows which tools the user has turned on or off. It looks at the file, because an agent can start before the
// app does.
type toolChoices struct {
	path   string
	seen   fileStamp
	chosen agenttools.Choices
}

type fileStamp struct {
	at   time.Time
	size int64
}

// changed looks again, and reports whether there is something new. While the file cannot be read, the last choices count.
func (t *toolChoices) changed() bool {
	var now fileStamp
	if info, err := os.Stat(t.path); err == nil {
		now = fileStamp{info.ModTime(), info.Size()}
	}
	if now == t.seen {
		return false
	}
	chosen, err := settings.AgentTools(t.path)
	if err != nil {
		return false
	}
	t.seen, t.chosen = now, chosen
	return true
}

func (t *toolChoices) follow(ctx context.Context, server *mcpserver.Server) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		if t.changed() {
			server.SetTools(t.chosen.On)
		}
	}
}

// settingsPath is "" if there is no place for settings.
func settingsPath() string {
	store, err := socket.StorePath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(store), "settings.json")
}

// hasComputers reports whether the user has added another computer. This only reads the list, and
// creates nothing.
func hasComputers() bool {
	store, err := socket.StorePath()
	if err != nil {
		return false
	}
	hosts, err := client.OpenHosts(hostkeys.Vault(remoteFolder(store)))
	return err == nil && len(hosts.List()) > 0
}

// launchApp opens the app if it is not running yet, detached from this MCP process.
func launchApp(ctx context.Context, c *control.Client, dir string) error {
	if _, _, err := c.List(ctx); !errors.Is(err, control.ErrNotRunning) {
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
		if _, _, err := c.List(ctx); err == nil {
			return nil
		}
	}
}
