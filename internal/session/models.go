package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// modelsTimeout is generous, because a CLI may have to ask its provider first.
const modelsTimeout = 20 * time.Second

// Model is a model that the user can choose in an AI CLI.
type Model struct {
	// ID is what the CLI takes as its model argument.
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// modelQuery asks an AI CLI for the models of the user's account. Nothing is sent to a model.
type modelQuery struct {
	args []string
	// send are the lines written to the CLI.
	send []string
	// read returns the models once a line of output has them, and nil before that.
	read func(line []byte) ([]Model, error)
}

// claudeModels uses the handshake of the Agent SDK. Safe mode leaves out the user's hooks and MCP
// servers, but not the login or the choice of models.
var claudeModels = modelQuery{
	args: []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--safe-mode", "--no-session-persistence",
	},
	send: []string{`{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}`},
	read: func(line []byte) ([]Model, error) {
		var m struct {
			Type     string
			Response struct {
				Error    string
				Response struct {
					Models []struct{ Value, DisplayName, Description string }
				}
			}
		}
		if json.Unmarshal(line, &m) != nil || m.Type != "control_response" {
			return nil, nil
		}
		if m.Response.Error != "" {
			return nil, errors.New(m.Response.Error)
		}
		models := []Model{}
		for _, x := range m.Response.Response.Models {
			// Without a model argument, Claude Code already uses its default.
			if x.Value != "default" {
				models = append(models, Model{x.Value, x.DisplayName, x.Description})
			}
		}
		return models, nil
	},
}

var codexModels = modelQuery{
	args: []string{"app-server"},
	send: []string{
		`{"id":0,"method":"initialize","params":{"clientInfo":{"name":"ai-cli-interactive","title":"AI CLI Interactive","version":"1"}}}`,
		`{"method":"initialized"}`,
		`{"id":1,"method":"model/list","params":{"limit":200}}`,
	},
	read: func(line []byte) ([]Model, error) {
		var m struct {
			ID     *int
			Error  *struct{ Message string }
			Result struct {
				Data []struct {
					Model, DisplayName, Description string
					Hidden                          bool
				}
			}
		}
		if json.Unmarshal(line, &m) != nil || m.ID == nil {
			return nil, nil
		}
		if m.Error != nil {
			return nil, errors.New(m.Error.Message)
		}
		if *m.ID != 1 {
			return nil, nil
		}
		models := []Model{}
		for _, x := range m.Result.Data {
			if !x.Hidden {
				models = append(models, Model{x.Model, x.DisplayName, x.Description})
			}
		}
		return models, nil
	},
}

// Models asks an AI CLI which models the user can choose.
func (m *Manager) Models(ctx context.Context, kind Kind) ([]Model, error) {
	a, ok := agents[kind]
	if !ok {
		return nil, fmt.Errorf("Unknown terminal type: %s", kind)
	}
	m.mu.Lock()
	path := a.program(m.cfg)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()
	models, err := a.models.run(ctx, path, ChildEnv(m.cfg.Env))
	if err != nil {
		return nil, fmt.Errorf("Cannot get the models from %s: %w", a.label, err)
	}
	out := []Model{}
	for _, x := range models {
		// Anything else would be rejected when the terminal is opened.
		if modelRE.MatchString(x.ID) {
			out = append(out, x)
		}
	}
	return out, nil
}

func (q modelQuery) run(ctx context.Context, path string, env []string) ([]Model, error) {
	cmd := exec.CommandContext(ctx, path, q.args...)
	cmd.Env = env
	// Not a project folder, so that no project settings apply.
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	models, err := q.exchange(in, out)
	timedOut := ctx.Err()
	// The CLI would keep waiting for more input.
	_ = cmd.Cancel()
	_ = cmd.Wait()
	switch {
	case models != nil || err != nil:
		return models, err
	case timedOut != nil:
		return nil, errors.New("it did not answer in time")
	}
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if last := lines[len(lines)-1]; last != "" {
		return nil, errors.New(last)
	}
	return nil, errors.New("it stopped without an answer. It may be too old")
}

// exchange returns nil models if the output ends without an answer.
func (q modelQuery) exchange(in io.Writer, out io.Reader) ([]Model, error) {
	// A CLI that has already stopped shows in its output.
	_, _ = io.WriteString(in, strings.Join(q.send, "\n")+"\n")
	lines := bufio.NewReader(out)
	for {
		line, end := lines.ReadBytes('\n')
		if models, err := q.read(line); models != nil || err != nil {
			return models, err
		}
		if end != nil {
			return nil, nil
		}
	}
}
