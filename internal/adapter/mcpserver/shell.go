package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
)

type shellArgs struct {
	Name string `json:"name" jsonschema:"Full shell name: project/terminal, as returned by shell_start and list"`
}

type shellStartArgs struct {
	Name         string `json:"name" jsonschema:"Terminal name within the project: lowercase letters, digits, and hyphens"`
	Cwd          string `json:"cwd" jsonschema:"Absolute working folder. The shell joins the project that contains this folder; if there is none, a new project is created"`
	Organization string `json:"organization,omitempty" jsonschema:"Name of the organization that the new project belongs to, as returned by list_organizations. Required if no project contains cwd. If there are several and the user has not said which one, ask them. Omit it if there is a project"`
}

type shellRunArgs struct {
	shellArgs
	Command        string `json:"command" jsonschema:"One line for the shell. For more, write a script and run that"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"Maximum time to wait for the command after the user has agreed, in seconds"`
}

type shellScreenArgs struct {
	shellArgs
	History     int `json:"history,omitempty" jsonschema:"Number of scrollback lines above the screen"`
	WaitSeconds int `json:"wait_seconds,omitempty" jsonschema:"Waits up to this many seconds until the shell is ready, and then reads the screen"`
}

// addShells adds the tools for shells that agents open. They are off until the user turns them on.
func addShells(server *Server, c *control.Client, launch func(context.Context) error) {
	add(server, &mcp.Tool{Name: "shell_start", Description: "Opens a new shell in the app, in which shell_run can run commands that the user should be able to watch, such as a dev server or tests. " +
		"Only shells opened with this tool can be used: the ones of the user are not available. Close it with shell_stop when it is no longer needed."},
		func(p map[string]*jsonschema.Schema) { p["name"].Pattern = session.NamePattern },
		func(ctx context.Context, a shellStartArgs) (string, error) {
			if err := launch(ctx); err != nil {
				return "", err
			}
			s, err := c.StartShell(ctx, a.Name, a.Cwd, a.Organization)
			return reportShell(ctx, c, s, err)
		})

	add(server, &mcp.Tool{Name: "shell_run", Description: "Asks the user to run one command in a shell from shell_start, waits until it is done, and returns the screen. " +
		"The user sees the whole command in the app window and decides each time, so tell them beforehand. If they decline, ask them what to change, and do not send it again unasked. " +
		"Only while the state is ready. What a program asks, such as for a password or yes or no, only the user may answer in the window: ask them to. " +
		"The exit code is not known, so let the command print it if you need it. If time runs out, the command goes on: follow up with shell_screen, and do not run it again.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: jsonschema.Ptr(true)}},
		func(p map[string]*jsonschema.Schema) {
			p["command"].MaxLength = jsonschema.Ptr(session.MaxCommand)
			limit(p["timeout_seconds"], 1, 600, "60")
		},
		func(ctx context.Context, a shellRunArgs) (string, error) {
			s, err := c.RunInShell(ctx, a.Name, a.Command, time.Duration(a.TimeoutSeconds)*time.Second)
			return reportShell(ctx, c, s, err)
		})

	add(server, &mcp.Tool{Name: "shell_screen", Description: "Reads the screen of a shell from shell_start as text, and its state: ready, running, confirm while the user has not decided about a command yet, ended, or saved.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(p map[string]*jsonschema.Schema) {
			limit(p["history"], 0, 5000, "0")
			limit(p["wait_seconds"], 0, 600, "0")
		},
		func(ctx context.Context, a shellScreenArgs) (string, error) {
			if a.WaitSeconds > 0 {
				if _, err := c.WaitShell(ctx, a.Name, time.Duration(a.WaitSeconds)*time.Second); err != nil {
					return "", err
				}
			}
			s, screen, err := c.ShellScreen(ctx, a.Name, a.History)
			if err != nil {
				return "", err
			}
			return shellText(s, screen), nil
		})

	add(server, &mcp.Tool{Name: "shell_stop", Description: "Closes a shell from shell_start, and ends everything that runs in it.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: jsonschema.Ptr(true)}},
		nil,
		func(ctx context.Context, a shellArgs) (string, error) {
			if err := c.StopShell(ctx, a.Name); err != nil {
				return "", err
			}
			return "Shell closed.", nil
		})
}

func reportShell(ctx context.Context, c *control.Client, s session.AgentShell, err error) (string, error) {
	if err != nil {
		return "", err
	}
	_, screen, err := c.ShellScreen(ctx, s.Info.Address(), 0)
	if err != nil {
		return "", err
	}
	return shellText(s, screen), nil
}

func shellText(s session.AgentShell, screen string) string {
	parts := []string{"shell: " + s.Info.Address(), "state: " + string(s.State)}
	switch {
	case s.State == session.ShellConfirm:
		parts = append(parts, fmt.Sprintf("The user has not decided about the command yet. Ask them to do it in the FoxTerm window, shell %q, then call shell_screen with wait_seconds.", s.Info.Address()))
	case s.Info.Declined:
		parts = append(parts, "The user declined to run the command. Ask them what to change, and do not send it again unasked.")
	case s.Info.Unsent != "":
		parts = append(parts, "The command was not run, because a program had started in the shell.")
	case s.State == session.ShellRunning:
		parts = append(parts, "A program is running. If it asks something, only the user may answer it, in the FoxTerm window.")
	}
	return strings.Join(append(parts, "", "screen:", screen), "\n")
}
