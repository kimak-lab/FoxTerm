package agentcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/pty"
)

// modelsTimeout is generous, because a CLI may have to ask its provider first.
const modelsTimeout = 20 * time.Second

// modelQuery asks an AI CLI for the models of the user's account. Nothing is sent to a model.
type modelQuery struct {
	args []string
	// send are the lines written to the CLI.
	send []string
	// read returns the models once a line of output has them, and nil before that.
	read func(line []byte) ([]session.Model, error)
}

// claudeModels uses the handshake of the Agent SDK. Safe mode leaves out the user's hooks and MCP
// servers, but not the login or the choice of models.
var claudeModels = modelQuery{
	args: []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--safe-mode", "--no-session-persistence",
	},
	send: []string{`{"type":"control_request","request_id":"models","request":{"subtype":"initialize"}}`},
	read: func(line []byte) ([]session.Model, error) {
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
		models := []session.Model{}
		for _, x := range m.Response.Response.Models {
			// Without a model argument, Claude Code already uses its default.
			if x.Value != "default" {
				models = append(models, session.Model{ID: x.Value, Label: x.DisplayName, Description: x.Description})
			}
		}
		return models, nil
	},
}

var codexModels = modelQuery{
	args: []string{"app-server"},
	send: []string{
		`{"id":0,"method":"initialize","params":{"clientInfo":{"name":"foxterm","title":"FoxTerm","version":"1"}}}`,
		`{"method":"initialized"}`,
		`{"id":1,"method":"model/list","params":{"limit":200}}`,
	},
	read: func(line []byte) ([]session.Model, error) {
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
		models := []session.Model{}
		for _, x := range m.Result.Data {
			if !x.Hidden {
				models = append(models, session.Model{ID: x.Model, Label: x.DisplayName, Description: x.Description})
			}
		}
		return models, nil
	},
}

func (q modelQuery) run(ctx context.Context, path string, env []string) ([]session.Model, error) {
	path, args, err := unwrap(path, q.args)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	// Not a project folder, so that no project settings apply.
	cmd.Dir = os.TempDir()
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
	kill, err := pty.StartTree(cmd)
	if err != nil {
		return nil, err
	}
	models, err := q.exchange(in, out)
	timedOut := ctx.Err()
	// The CLI would keep waiting for more input.
	kill()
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
func (q modelQuery) exchange(in io.Writer, out io.Reader) ([]session.Model, error) {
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
