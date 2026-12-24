// Package delegate has what agents on one computer of the user see of the sessions that they opened on
// another one.
//
// The control socket and the MCP server only know this package, and not the ones for remote access. So
// an agent cannot approve a device, or change what agents may use.
package delegate

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"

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

// ComputerPattern is the form of a computer's name in an Address, see ComputerName.
const ComputerPattern = `^[a-z0-9][a-z0-9-]{0,63}$`

// AddressPattern is the form of an Address: computer:project/terminal.
const AddressPattern = `^[a-z0-9][a-z0-9-]{0,63}:[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9-]{0,31}$`

// ComputerName turns the name that the user gave a computer into one for an Address. Two computers can
// end up with the same one.
func ComputerName(name string) string {
	name = strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
	if name == "" {
		return "computer"
	}
	return name
}

// Clean removes characters from a text of another computer that do not show, or that change how the
// text around them is read. A reader could miss them, and an agent would still follow them.
func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\u2028' || r == '\u2029':
			return '\n'
		case r == '\n' || r == '\t' || r == '\u200c' || r == '\u200d': // the last two join letters and emoji
			return r
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r >= 0xe0000 && r <= 0xe0fff:
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
}

// End returns the last characters of a text, and whether others were left out.
func End(text string, limit int) (string, bool) {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[len(runes)-limit:]), true
	}
	return text, false
}

// Address is the full name of a session on another computer, such as "desktop:shop/api".
type Address struct{ Computer, Project, Terminal string }

func (a Address) String() string { return a.Computer + ":" + a.Project + "/" + a.Terminal }

var addressRE = regexp.MustCompile(AddressPattern)

// ParseAddress reads what String returns.
func ParseAddress(name string) (Address, error) {
	if !addressRE.MatchString(name) {
		return Address{}, errors.New("Use the full name of a session on another computer, such as desktop:shop/api.")
	}
	computer, rest, _ := strings.Cut(name, ":")
	project, terminal, _ := strings.Cut(rest, "/")
	return Address{computer, project, terminal}, nil
}

// Computers does what agents on this computer ask of the other ones.
type Computers interface {
	List(ctx context.Context) ([]Computer, error)
	Start(ctx context.Context, computer string, s Start) (Session, error)
	// Write adds text to the draft, or replaces it.
	Write(ctx context.Context, a Address, text string, replace bool) (Draft, error)
	// Submit asks the user whether to send the draft.
	Submit(ctx context.Context, a Address) (Session, error)
	// Wait returns the latest state once that happens or time runs out. It goes on after the connection
	// was lost for a while.
	Wait(ctx context.Context, a Address, until session.WaitFor, timeout time.Duration) (View, error)
	Read(ctx context.Context, a Address, history int) (View, error)
	Stop(ctx context.Context, a Address) error
}
