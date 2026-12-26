// Package api has the messages between two computers with FoxTerm: the one that connects (the client)
// and the one whose terminals it uses (the host).
//
// First, "foxterm connect" and the app on the host agree on whether there is a connection at all, with
// one line of text each. Then the two apps talk through it with package wire.
package api

import (
	"encoding/json"
	"runtime"

	"foxterm/internal/delegate"
	"foxterm/internal/files"
	"foxterm/internal/remote/wire"
	"foxterm/internal/session"
)

// Protocol has the versions of the messages below that this app understands. The host refuses a
// request with a field that it does not know, so a new field needs a new version, or a feature that the
// host has to have. The client ignores new fields in answers.
var Protocol = wire.Range{Min: 1, Max: 1}

// Features that not every version has, see wire.Hello.
const (
	// FeatureAgents means that the app knows the operations for agents, and the answers to their
	// questions.
	FeatureAgents = "agents"
	// FeaturePorts means that the app knows the operations for ports, and the stream frames of package
	// wire. A client must not send either to a host without it.
	FeaturePorts = "ports"
	// FeaturePortsOnly is not about what the app knows: the client says with it that this connection is
	// only for ports. The host then says so in its log, and refuses the operations for anything else.
	FeaturePortsOnly = "ports-only"
	// FeatureFiles means that the app knows the operations for the files of a project. A client must not
	// send them to a host without it.
	FeatureFiles = "files"
)

// Hello is what this app starts a connection with.
func Hello(app string) wire.Hello {
	return wire.Hello{Protocol: Protocol, App: app, OS: runtime.GOOS, Features: []string{FeatureAgents, FeaturePorts, FeatureFiles}}
}

// PortsHello is what a client starts its connection for ports with.
func PortsHello(app string) wire.Hello {
	h := Hello(app)
	h.Features = append(h.Features, FeaturePortsOnly)
	return h
}

// Caller is the line that "foxterm connect" sends to the app. It says who runs it.
type Caller struct {
	// From and To are the two ends of the ssh connection, empty if there is none.
	From string `json:"from"`
	To   string `json:"to"`
	// Child means that it runs in a session of an AI CLI, and Pids are its parents.
	Child bool  `json:"child"`
	Pids  []int `json:"pids"`
}

// Marker starts the line that "foxterm connect" prints. Its Status follows. Before the line, there
// can be anything that the user's setup of the shell prints.
const Marker = "FOXTERM-CONNECT 1 "

// Status says whether there is a connection to the app.
type Status string

const (
	OK Status = "ok"
	// Off means that the user has not turned remote access on.
	Off        Status = "off"
	NotRunning Status = "not-running"
	// InSession means that an AI CLI runs the command.
	InSession Status = "in-session"
	// Address means that the connection does not come from a local network or a VPN.
	Address Status = "address"
)

// Operations that need no approval. The others are listed in package access.
const (
	Ping   = "ping"
	Ack    = "ack"
	Enroll = "enroll"
)

// Operations for the ports of the host. A connection that uses them carries the TCP connections as
// streams, see wire.Mux, and the client numbers the streams.
//
// PortOff, PortWindow, and PortClose are also the names of events of the host.
const (
	// PortOn has PortOnArgs, and turns a port on for this connection. It is needed before PortOpen.
	PortOn = "port-on"
	// PortOff has PortArgs. As an event, it has PortOffEvent, and says that the host has turned the port
	// off.
	PortOff = "port-off"
	// PortOpen has PortOpenArgs. It is answered once the host is connected to the port.
	PortOpen = "port-open"
	// PortWindow has PortWindowArgs, and is not answered. See wire.MuxConfig.
	PortWindow = "port-window"
	// PortClose has PortStreamArgs, and is not answered. It breaks a stream off.
	PortClose = "port-close"
)

// Operations that read the folders and files of a project of the host, see package files. They change
// nothing, and there is none for agents. What is large is answered in pieces, see FilePart, so that
// what is typed and shown in the terminals goes in between.
const (
	// FilesList has FilesArgs. The pieces of its answer are a files.Listing as JSON.
	FilesList = "files-list"
	// FilesRead has ReadFileArgs, and is answered with a FileStart. Its pieces are the text of the file.
	FilesRead = "files-read"
	// FilesMore has MoreArgs, and is answered with the FilePart after the one that named it.
	FilesMore = "files-more"
	// FilesExist has FilesExistArgs. The answer says for each path whether it is a file.
	FilesExist = "files-exist"
)

// MaxFilesExist is how many paths FilesExist looks at in one request.
const MaxFilesExist = 16

// Request is a message from the client.
type Request struct {
	// ID is repeated in the answer. There is no answer if it is 0.
	ID uint64 `json:"id"`
	Op string `json:"op"`
	// At is when the user did this, on the clock of the host and in milliseconds. The host refuses
	// what arrives much later, because the user has seen another screen since then.
	At   int64           `json:"at"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Message is an answer to a request, or an event.
type Message struct {
	ID     uint64          `json:"id,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
	Event  string          `json:"event,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// Code tells the errors apart that the client reacts to.
type Code string

const (
	// Failed is for everything that is only shown to the user.
	Failed        Code = "failed"
	UnknownDevice Code = "unknown-device"
	NoRight       Code = "no-right"
	Stale         Code = "stale"
	// EnrollClosed means that the owner is not adding a device now.
	EnrollClosed  Code = "enroll-closed"
	EnrollBusy    Code = "enroll-busy"
	EnrollRefused Code = "enroll-refused"
	// AgentsOff means that the owner has not allowed agents on this device.
	AgentsOff Code = "agents-off"
	// NotFound is the same for what does not exist and for what an agent may not use.
	NotFound Code = "not-found"
	// Busy means that too many requests of agents are running, and TooMany that too many sessions are.
	Busy    Code = "busy"
	TooMany Code = "too-many-sessions"
	// NothingListens means that the host cannot connect to a port, because no program listens there.
	NothingListens Code = "nothing-listens"
	// PortNotOn means that the port is not on for this connection, or not anymore.
	PortNotOn Code = "port-not-on"
	// PortTurnedOff means that the user of the host has turned the port off, so it is not turned on
	// again until the user of the client asks for it, see PortOnArgs.
	PortTurnedOff Code = "port-turned-off"
)

type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Events.
const (
	// Projects has the list of projects, after every change.
	Projects = "projects"
	// Screen starts a terminal over. Its contents follow as output.
	Screen = "screen"
	Size   = "size"
	// End is the last event of a watch.
	End = "end"
)

type (
	Pong struct {
		// Now is the clock of the host, in milliseconds.
		Now int64 `json:"now"`
	}
	AckArgs struct {
		// Bytes of output that the client has dealt with since the last ack.
		Bytes int `json:"bytes"`
	}
	EnrollArgs struct {
		// Name is a suggestion for the owner.
		Name string `json:"name"`
	}
	WatchArgs struct {
		// Watch is a number that the client chooses, for the events and output of this terminal.
		Watch    uint32 `json:"watch"`
		Terminal string `json:"terminal"`
	}
	WatchResult struct {
		// Viewer is the ID that this watch has in Info.Controller.
		Viewer string `json:"viewer"`
	}
	// OfWatch has the arguments of unwatch and take-control, and the data of End.
	OfWatch struct {
		Watch uint32 `json:"watch"`
	}
	InputArgs struct {
		Watch     uint32 `json:"watch"`
		Data      string `json:"data"`
		ConfirmID string `json:"confirmId"`
	}
	// SizeArgs has the arguments of resize and the data of Screen and Size.
	SizeArgs struct {
		Watch uint32 `json:"watch"`
		Cols  int    `json:"cols"`
		Rows  int    `json:"rows"`
		// By is the viewer that set the size, only in events.
		By string `json:"by,omitempty"`
	}
	ConfirmArgs struct {
		Terminal  string `json:"terminal"`
		ConfirmID string `json:"confirmId"`
		OK        bool   `json:"ok"`
		// Shown and Empty are only sent for a question that has a text, see session.Answer. A host
		// without FeatureAgents has no such questions.
		Shown bool `json:"shown,omitempty"`
		Empty bool `json:"empty,omitempty"`
	}
	// PortArgs says which port is meant, and for which project. There is no name or address: the host
	// only connects to its own loopback.
	PortArgs struct {
		ProjectID string `json:"projectId"`
		Port      int    `json:"port"`
	}
	// PortOffEvent says which port the host has turned off.
	PortOffEvent struct {
		PortArgs
		// Gone means that the project was removed, and not that the user of the host has turned the port
		// off. The list of projects without it may arrive after this, on the other connection.
		Gone bool `json:"gone,omitempty"`
	}
	PortOnArgs struct {
		PortArgs
		// Again means that the client turns the port on by itself, such as after a connection was lost,
		// and not because its user has just asked. The host then refuses with PortTurnedOff if its user
		// has turned the port off, which the client may not have heard.
		Again bool `json:"again,omitempty"`
	}
	PortOpenArgs struct {
		// Stream is the number of the new stream, see wire.Mux.Open.
		Stream uint32 `json:"stream"`
		PortArgs
	}
	// PortWindowArgs says that there is room for more bytes of a stream, or of the connection if
	// Stream is 0.
	PortWindowArgs struct {
		Stream uint32 `json:"stream"`
		Bytes  int    `json:"bytes"`
	}
	PortStreamArgs struct {
		Stream uint32 `json:"stream"`
	}
	// FilesArgs says which folder of which project is meant. Path is relative to the folder of the
	// project and separated by "/" on every system, and is empty for that folder itself. The host
	// decides where the project is.
	FilesArgs struct {
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
	}
	ReadFileArgs struct {
		ProjectID string `json:"projectId"`
		Path      string `json:"path"`
		// Reveal asks for the text of a file with a secret name, after the user asked to see it.
		Reveal bool `json:"reveal,omitempty"`
	}
	FilesExistArgs struct {
		ProjectID string   `json:"projectId"`
		Paths     []string `json:"paths"`
	}
	MoreArgs struct {
		Next uint64 `json:"next"`
	}
	// FilePart is a piece of a larger answer.
	FilePart struct {
		Data []byte `json:"data,omitempty"`
		// Next is what to ask FilesMore with for the piece after this one. It is 0 for the last one.
		Next uint64 `json:"next,omitempty"`
	}
	// FileStart is what files.Read says about a file, without Text: that is in the pieces.
	FileStart struct {
		files.File
		FilePart
	}
	OfTerminal struct {
		Terminal string `json:"terminal"`
	}
	StartArgs struct {
		ProjectID      string       `json:"projectId"`
		Kind           session.Kind `json:"kind"`
		Name           string       `json:"name"`
		Model          string       `json:"model"`
		PermissionMode string       `json:"permissionMode"`
	}
	// AgentArgs says which session of an agent is meant, by its names. There is no ID, because an
	// agent only knows the names.
	AgentArgs struct {
		Project  string `json:"project"`
		Terminal string `json:"terminal"`
	}
	AgentDraftArgs struct {
		AgentArgs
		Text    string `json:"text"`
		Replace bool   `json:"replace"`
	}
	AgentWaitArgs struct {
		AgentArgs
		Until   session.WaitFor `json:"until"`
		Seconds int             `json:"seconds"`
	}
	AgentReadArgs struct {
		AgentArgs
		// History is how many lines above the screen are read.
		History int `json:"history"`
	}
	AgentProjects struct {
		Projects []delegate.Project `json:"projects"`
	}
	// ProjectArgs has the arguments of the operations on projects. Each uses some of them.
	ProjectArgs struct {
		ProjectID string `json:"projectId,omitempty"`
		Name      string `json:"name,omitempty"`
		Path      string `json:"path,omitempty"`
	}
	MoveArgs struct {
		ProjectID string `json:"projectId"`
		Before    string `json:"before"`
		Pinned    bool   `json:"pinned"`
	}
	ModelsArgs struct {
		Kind session.Kind `json:"kind"`
	}
	// FolderArgs asks for the folder Child in Path. Without a path, it is the home folder.
	FolderArgs struct {
		Path  string `json:"path"`
		Child string `json:"child"`
	}
	Folder struct {
		Path string `json:"path"`
		// Parent is empty at the top.
		Parent string `json:"parent"`
		// Folders are the names of the folders in it, without hidden ones.
		Folders []string `json:"folders"`
		// More means that some were left out.
		More bool `json:"more"`
	}
	// Defaults is what the settings of the host say a new terminal starts with.
	Defaults struct {
		Kind   session.Kind `json:"kind"`
		Claude Preset       `json:"claude"`
		Codex  Preset       `json:"codex"`
	}
	Preset struct {
		Model          string `json:"model"`
		PermissionMode string `json:"permissionMode"`
	}
)
