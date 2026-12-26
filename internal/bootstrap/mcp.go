package bootstrap

import (
	"context"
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
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/procenv"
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
	child := procenv.InChild()
	if !child {
		ask, cancel := context.WithTimeout(ctx, 2*time.Second)
		child = app.InChild(ask, procenv.Ancestors())
		cancel()
	}
	server := mcpserver.New(version, app, launch, child, !child && hasComputers())
	return server.Run(ctx, &mcp.StdioTransport{})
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
