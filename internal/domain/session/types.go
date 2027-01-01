// Package session has the rules of projects and their terminals: what a session is, how its status follows from what an
// AI CLI reports, and what may be typed into it. It touches neither files nor programs.
package session

import (
	"errors"
	"fmt"
	"slices"
)

// NamePattern is the valid form of project and terminal names.
const NamePattern = `^[a-z0-9][a-z0-9-]{0,31}$`

// AddressPattern is the form of a terminal's full name: project/terminal.
const AddressPattern = `^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9-]{0,31}$`

// ModelPattern is the valid form of a model alias or ID.
const ModelPattern = `^[A-Za-z0-9][\w.:/\[\]-]*$`

var (
	// PermissionModes are the permission modes that can be chosen when opening a session, from the UI or MCP.
	PermissionModes = []string{"manual", "plan", "acceptEdits"}
)

// AutoMode leaves permission decisions to the CLI's own classifier. Only the user may choose it, in
// the UI: for a new terminal, or in the settings, which MCP sessions follow. Over MCP, the Shift+Tab
// key can still switch a running session to it.
const AutoMode = "auto"

// DefaultMode passes no permission flag, so the CLI's own configuration decides, which may allow
// more than AutoMode. Like AutoMode, only the user may choose it.
const DefaultMode = "default"

// Kind is the type of program in a terminal.
type Kind string

const (
	Claude Kind = "claude"
	Codex  Kind = "codex"
	// Shell is only available from the UI. Over MCP, a shell would bypass the permission guards.
	Shell Kind = "shell"
)

// Preset is the model and permission mode that the settings give an AI CLI. An empty model means
// the CLI's own default.
type Preset struct {
	Model          string
	PermissionMode string
}

// Options are the settings that can change while the app is running.
type Options struct {
	// Presets are used by sessions opened over MCP, by type, where the agent names no model or
	// permission mode.
	Presets map[Kind]Preset
	// Claude is the path or name of the claude program.
	Claude string
	// Codex is the path or name of the codex program.
	Codex string
	// Shell is the path of the shell; it defaults to DefaultShell.
	Shell string
	// Scrollback is the number of lines kept above the screen; it defaults to 10,000.
	Scrollback int
	// Light means the UI shows terminals on a light background.
	Light bool
	// SkipConfirm lets Submit press Enter without asking the user.
	SkipConfirm bool
}

// StartOptions selects the project by ProjectID, or by Cwd if ProjectID is empty.
type StartOptions struct {
	ProjectID string `json:"projectId"`
	// Kind defaults to Claude.
	Kind Kind `json:"kind"`
	// Name may be empty; it is then derived from the terminal type.
	Name string `json:"name"`
	// Cwd defaults to the project folder.
	Cwd            string `json:"cwd"`
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
}

// Info is the state of a session at one point in time.
type Info struct {
	// ID changes every time the terminal is reopened.
	ID          string   `json:"id"`
	ProjectID   string   `json:"projectId"`
	Project     string   `json:"project"`
	Kind        Kind     `json:"kind"`
	Name        string   `json:"name"`
	Cwd         string   `json:"cwd"`
	Status      Status   `json:"status"`
	SessionID   string   `json:"sessionId"`
	LastMessage string   `json:"lastMessage"`
	Error       string   `json:"error"`
	Waiting     []string `json:"waiting"`
	// Resumable means there is a conversation that can be continued.
	Resumable bool `json:"resumable"`
	// Declined means the user refused the last request to send.
	Declined bool `json:"declined"`
	// ConfirmID is a new ID for every question of Submit, while Status is Confirm.
	ConfirmID string `json:"confirmId"`
	// Controller is the ID of the viewer that decides on the size, or "" for the app window.
	Controller string `json:"controller"`
	// Origin is the computer whose agent opened the session, or nil if it was not opened from another one.
	Origin *Origin `json:"origin,omitempty"`
	// ByAgent means that the terminal is a shell that an agent on its computer opened, and that agents there can read it.
	ByAgent bool `json:"byAgent,omitempty"`
	// Messages is how many messages of other agents wait for the session.
	Messages int `json:"messages,omitempty"`
	// Question is what Confirm is about, if an agent on another computer asks, one in another session has sent a message, or one
	// wants to run a command in a shell.
	Question *SendQuestion `json:"question,omitempty"`
	// Unsent is why the last text of an agent on another computer was not sent, or "".
	Unsent Unsent `json:"unsent,omitempty"`
	// BrowserError is why a session that the user allows to use a browser was opened without one, or "".
	BrowserError string `json:"browserError,omitempty"`
	// Worktree is the worktree of FoxTerm that the folder of the terminal is in, or nil.
	Worktree *Worktree `json:"worktree,omitempty"`
	// Turn is the last turn of an AI CLI that has ended, or nil before the first one. It is never set by a
	// computer with an earlier version.
	Turn *Turn `json:"turn,omitempty"`
	// Bot means that this is no terminal but a chat with a bot, and ID the one of the chat. Only notifications have those, and
	// another computer cannot say it.
	Bot bool `json:"-"`
}

// Address is the terminal's full name in MCP, or the name of a bot.
func (i Info) Address() string {
	if i.Bot {
		return i.Name
	}
	return i.Project + "/" + i.Name
}

// Project is one folder and the terminals in it.
type Project struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Pinned projects come before all others.
	Pinned    bool   `json:"pinned"`
	Terminals []Info `json:"terminals"`
	// Layout is how the terminals are arranged on screen. The UI adds any terminals missing from it.
	Layout []Row `json:"layout"`
}

// Row is one grid row. Row heights and tile widths are percentages.
type Row struct {
	Height float64 `json:"height"`
	Tiles  []Tile  `json:"tiles"`
}

type Tile struct {
	Name  string  `json:"name"`
	Width float64 `json:"width"`
}

// ErrMoved is why nothing is done in the folder that a project had before.
var ErrMoved = errors.New("The project is in another folder now.")

// Origin is the other computer whose agent opened a session.
type Origin struct {
	// Device is the ID of the computer, and Name what the user calls it here.
	Device string `json:"device"`
	Name   string `json:"name"`
	// Moved means that the project got another folder after that. Agents on the computer can then never use
	// the session again, because the user did not allow them the folder that it is in.
	Moved bool `json:"moved,omitempty"`
}

type WaitFor string

const (
	// ForReady is until a session that was just opened accepts a prompt.
	ForReady WaitFor = "ready"
	// ForAnswer is until the user has answered the question of Ask.
	ForAnswer WaitFor = "answer"
	// ForDone is until the session finishes working, asks something, or needs permission.
	ForDone WaitFor = "done"
)

// Reached reports whether there is nothing left to wait for with a status.
func (w WaitFor) Reached(s Status) bool {
	switch w {
	case ForReady:
		return s != Starting
	case ForAnswer:
		return s != Confirm
	}
	return !slices.Contains([]Status{Working, Starting, Confirm}, s)
}

// MaxDraft is the longest draft that can be sent, in characters.
const MaxDraft = 20_000

// SendQuestion asks the user whether to send a text of an agent on another computer or in another session.
type SendQuestion struct {
	// From is the name of that computer, or with Agent, of that session.
	From string `json:"from"`
	// Agent means that the text is a message of an agent in another session on this computer.
	Agent bool `json:"agent,omitempty"`
	// Long means that the user is asked because of how many messages have followed from each other.
	Long bool `json:"long,omitempty"`
	// Text is exactly what is typed if the user agrees.
	Text string `json:"text"`
	// Leftover means that the input of the CLI may hold other text, which would be sent as well. The
	// user has to clear it first.
	Leftover bool `json:"leftover"`
}

// Answer is what the user chose in the window.
type Answer struct {
	OK bool `json:"ok"`
	// Shown means that the window shows SendQuestion.Text.
	Shown bool `json:"shown"`
	// Empty means the user has checked that the input of the CLI is empty.
	Empty bool `json:"empty"`
}

// Unsent is why a text was not sent.
type Unsent string

const (
	// Withdrawn means the text was discarded, because the session went on without it or the agent
	// lost its access. Nothing was typed.
	Withdrawn Unsent = "withdrawn"
	// Incomplete means the session changed after the text was typed, so Enter was not pressed.
	Incomplete Unsent = "incomplete"
)

// Person is who types. The zero value is the owner of this computer, on any device of theirs.
type Person struct {
	ID, Name string
}

// Owner reports whether this is the owner of this computer, who can always take control.
func (p Person) Owner() bool { return p.ID == "" }

// Seat is where someone types from. The zero value is the app window of this computer.
type Seat struct {
	Person Person
	// Device is the ID of an approved device.
	Device string
	// Connection tells connections apart, so that control is free once the one that it was used from has
	// ended. It is empty for the app window.
	Connection string
}

// ControlKind says what has happened between two persons.
type ControlKind string

const (
	// ControlChanged only says that Controls may return something else.
	ControlChanged ControlKind = ""
	// ControlAsk means that By has asked Other, who has control.
	ControlAsk ControlKind = "ask"
	// ControlGive and ControlKeep are the answers of By to Other, who had asked.
	ControlGive ControlKind = "give"
	ControlKeep ControlKind = "keep"
	// ControlTakeOver means that the owner, By, has taken control from Other.
	ControlTakeOver ControlKind = "take-over"
	// ControlTake means that By has control of a terminal that was free. Other had it last, and is nil if
	// nobody had it.
	ControlTake ControlKind = "take"
	// ControlFree means that By had asked, and that control is free now.
	ControlFree ControlKind = "free"
)

type ControlEvent struct {
	Kind                ControlKind
	Terminal, ProjectID string
	By                  Seat
	Other               *Seat
}

// Control is a terminal that someone has control of.
type Control struct {
	Terminal, ProjectID string
	Holder              Seat
	// Request is the ID of an open request for control, or "". Asker made it.
	Request string
	Asker   Seat
}

// Worktree is one that FoxTerm has made.
type Worktree struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
}

// RunningError means that terminals run in a folder.
type RunningError struct{ Terminals []string }

func (e *RunningError) Error() string {
	return fmt.Sprintf("Close the terminals that run in it first: %s", joinNames(e.Terminals))
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

// AllHistory asks for everything above the screen.
const AllHistory = -1

// Size is the size of a terminal. Output after it is meant for that size.
type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	// By is the ID of the viewer that set it.
	By string `json:"by"`
}

// Update is one step of what a terminal shows. It has one of Screen, Output, and Size.
type Update struct {
	// Seq counts the updates of one viewer, from 1.
	Seq uint64
	// Screen replaces everything that was shown before. The first update always has one, and so has
	// the one after output that was dropped because the viewer was too slow.
	Screen *Screen
	Output []byte
	Size   *Size
}

// Output is output or a new size for one viewer in the window.
type Output struct {
	ID     string `json:"id"`
	Viewer string `json:"viewer"`
	Seq    uint64 `json:"seq"`
	Data   []byte `json:"data"`
	Size   *Size  `json:"size"`
	// Reset means that the terminal starts over with Size, and that its contents follow. This only
	// happens with terminals of other computers.
	Reset bool `json:"reset"`
}

// Attached is what a new viewer in the window starts with.
type Attached struct {
	Screen
	// Data replaces the text of the screen. That can end in the middle of a character, which would
	// get lost on the way to the window as text.
	Data   []byte `json:"data"`
	Viewer string `json:"viewer"`
	// Seq is the number of the last update already included in the screen.
	Seq uint64 `json:"seq"`
}

// Model is a model that the user can choose in an AI CLI.
type Model struct {
	// ID is what the CLI takes as its model argument.
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// MCPServer is the MCP server of the browser, which FoxTerm adds to a session of an AI CLI that the user
// allows to use a browser. Its tools run without asking the user. A session without it is not told of it
// at all. This package does not know how the browser works: Config.Browser does.
type MCPServer struct {
	// Name is the name of the server in the CLI. The user is not likely to have a server with it, which
	// Codex would merge with this one.
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	// Tools are the names of its tools. Claude Code is allowed to run each by its name rather than the
	// whole server, so that the rules cannot cover anything else, however it reads a name with "__" in
	// it, such as that of a server of the user that begins like this one.
	Tools []string
	// Folder is private to the session, for the file that Claude Code reads the server from.
	Folder string
	// Close takes back what the server was given. It is called when the program of the session has ended.
	Close func()
}

// Screen is terminal content that can be written to an empty emulator of the same size. After that,
// the emulator handles further output of the program like the one the content comes from.
type Screen struct {
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}
