// Package delegate has what agents on one computer of the user see of the sessions that they opened on
// another one.
//
// The control socket and the MCP server only know this package, and not the ones for remote access. So
// an agent cannot approve a device, or change what agents may use.
package delegate

import (
	"context"
	"errors"
	"strings"

	"foxterm/internal/session"
)

const (
	// MaxText is how much of an answer or a screen an agent gets, in characters. It is the end of it.
	MaxText = 20_000
	// MaxHistory is how many lines above the screen an agent can ask for.
	MaxHistory = 200
)

// Project is a project that the user of the other computer has allowed.
type Project struct {
	Name string `json:"name"`
	// Sessions are only those that were opened by agents on this computer.
	Sessions []Session `json:"sessions"`
}

// Session has no path and no ID, because an agent has no use for them.
type Session struct {
	Project string         `json:"project"`
	Name    string         `json:"name"`
	Kind    session.Kind   `json:"kind"`
	Status  session.Status `json:"status"`
	// Declined means the user refused the last request to send.
	Declined bool `json:"declined"`
	// Unsent is why the last text was not sent, or "".
	Unsent session.Unsent `json:"unsent"`
}

// View is a session with what it shows. All of its texts come from the other computer.
type View struct {
	Session
	// Waiting says what the user has to decide.
	Waiting     []string `json:"waiting"`
	Error       string   `json:"error"`
	LastMessage string   `json:"lastMessage"`
	Screen      string   `json:"screen"`
	// Cut means that the start of LastMessage or Screen is missing.
	Cut bool `json:"cut"`
	// Draft is the text that was not sent yet.
	Draft string `json:"draft"`
}

// Draft is a session with all of the text that was not sent yet.
type Draft struct {
	Session
	Text string `json:"text"`
}

// Start says which session to open. The session is always opened in the folder of the project.
type Start struct {
	Project        string       `json:"project"`
	Name           string       `json:"name"`
	Kind           session.Kind `json:"kind"`
	Model          string       `json:"model"`
	PermissionMode string       `json:"permissionMode"`
}

// Computer is another computer of the user.
type Computer struct {
	// Name is the one in an Address.
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// Problem says why agents cannot use the computer now, or is empty.
	Problem  string    `json:"problem"`
	Projects []Project `json:"projects"`
}

// Address is the full name of a session on another computer, such as "desktop:shop/api".
type Address struct{ Computer, Project, Terminal string }

func (a Address) String() string { return a.Computer + ":" + a.Project + "/" + a.Terminal }

// ParseAddress reads what String returns.
func ParseAddress(name string) (Address, error) {
	computer, rest, _ := strings.Cut(name, ":")
	project, terminal, _ := strings.Cut(rest, "/")
	if computer == "" || project == "" || terminal == "" || strings.ContainsAny(terminal, ":/") || strings.Contains(project, ":") {
		return Address{}, errors.New("Use the full name of a session on another computer, such as desktop:shop/api.")
	}
	return Address{computer, project, terminal}, nil
}

// Computers does what agents on this computer ask of the other ones.
type Computers interface {
	List(ctx context.Context) []Computer
	Start(ctx context.Context, computer string, s Start) (Session, error)
	// Write adds text to the draft, or replaces it.
	Write(ctx context.Context, a Address, text string, replace bool) (Draft, error)
	// Submit asks the user whether to send the draft.
	Submit(ctx context.Context, a Address) (Session, error)
	Wait(ctx context.Context, a Address, until session.WaitFor) (View, error)
	Read(ctx context.Context, a Address, history int) (View, error)
	Stop(ctx context.Context, a Address) error
}
