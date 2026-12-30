// Package api has the messages between two computers with FoxTerm: the one that connects (the client)
// and the one whose terminals it uses (the host).
//
// The two apps talk through their connection with package wire. Each of them first sends a wire.Hello, see
// wire.Greet and wire.Welcome.
package api

import (
	"encoding/json"
	"runtime"

	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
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
	// FeaturePresence means that the app knows Presence. A client says with it that it reports where its
	// user is, and that it sends a sign of life every second. A host sends the list of people only to a
	// client that has asked for it.
	FeaturePresence = "presence"
	// FeatureControl means that the app knows who has control of a terminal. A host tells a client with it,
	// and takes its ControlAsk and ControlAnswer. A host keeps to the rules of control with every client.
	FeatureControl = "control"
	// FeatureFollow means that the app knows who follows the view of whom. A host takes Follow and Scroll in
	// PresenceArgs with it. A client says with it that it shows its user who follows them, so that it can be
	// followed.
	FeatureFollow = "follow"
	// FeatureDrafts means that the app knows the operations for the shared drafts of sessions. A client
	// must not send them to a host without it. A host sends the event DraftChanged only for drafts that a
	// client has opened.
	FeatureDrafts = "drafts"
	// FeatureDraftSend means that the app knows DraftSend and DraftAsk. A client must not send them to a
	// host without it.
	FeatureDraftSend = "draft-send"
	// FeatureDirect means that a host can try to connect without the relay, see Direct.
	FeatureDirect = "direct"
	// FeatureOwnJoin means that a host takes OwnJoin. A client says with it that its connection is only for that.
	FeatureOwnJoin = "own-join"
	// FeatureNearby means that a host answers Nearby.
	FeatureNearby = "nearby"
	// FeatureComments means that the app knows the operations for comments. A client must not send them to
	// a host without it. A host sends the event CommentsChanged only to a client that has asked for it.
	FeatureComments = "comments"
	// FeatureScreen means that the app can share the screen of its computer, see ScreenOpen. Only a host has
	// it, and only on a system where that is possible at all. A client must not send the operations to a host
	// without it.
	FeatureScreen = "screen"
	// FeatureScreenOnly is like FeaturePortsOnly, for the screen: the host sends pictures only on such a
	// connection, and refuses the operations for anything else on it.
	FeatureScreenOnly = "screen-only"
	// FeatureScreenClipboard means that the app knows the operations for the clipboard of the screen. A
	// client must not send them to a host without it, and a host sends their events only to a client with it.
	FeatureScreenClipboard = "screen-clipboard"
)

// Hello is what this app starts a connection with.
func Hello(app string) wire.Hello {
	return wire.Hello{Protocol: Protocol, App: app, OS: runtime.GOOS, Features: []string{FeatureAgents, FeaturePorts, FeatureFiles, FeaturePresence, FeatureControl, FeatureFollow, FeatureDrafts, FeatureDraftSend, FeatureComments}}
}

// PortsHello is what a client starts its connection for ports with.
func PortsHello(app string) wire.Hello {
	h := Hello(app)
	h.Features = append(h.Features, FeaturePortsOnly)
	return h
}

// ScreenHello is what a client starts its connection for the screen with.
func ScreenHello(app string) wire.Hello {
	h := Hello(app)
	h.Features = append(h.Features, FeatureScreenOnly, FeatureScreenClipboard)
	return h
}

// Operations that need no approval. The others are listed in package access.
const (
	Ping   = "ping"
	Ack    = "ack"
	Enroll = "enroll"
	// Renew has CertArgs with the next certificate of a guest. It is only for them.
	Renew = "renew"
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

// Presence says where the user of the client is, and has PresenceArgs. It is sent only when that
// changes, and is not answered. The host then sends the event PeopleChanged, now and after every
// change. There is none for agents.
const Presence = "presence"

// Operations for control of a terminal, which only matters between different persons: while one of them has
// it, the host refuses what another one types, and "take-control" of one who is not the owner. There is
// none for agents.
const (
	// ControlAsk has OfWatch, and asks who has control of the terminal of a watch to give it up.
	ControlAsk = "control-ask"
	// ControlAnswer has ControlAnswerArgs.
	ControlAnswer = "control-answer"
)

// Operations for the shared draft of a session of an AI CLI: the text that everyone who may write there
// sees and edits together before it is sent. The host is its authority, see package shared. Nothing of it
// reaches the terminal, and there is no operation for agents.
const (
	// DraftOpen has DraftOpenArgs, and is answered with a DraftState. From then on, the event DraftChanged
	// follows every change, until DraftClose or the end of the connection.
	DraftOpen = "draft-open"
	// DraftPush has DraftPushArgs. The answer is empty: the changes are confirmed by the event, which has
	// them under the client ID of who sent them. The host ends the connection on changes that are not
	// valid, or too many pushes.
	DraftPush = "draft-push"
	// DraftClose has OfTerminal.
	DraftClose = "draft-close"
	// DraftSend has DraftSendArgs, and types the draft into the terminal and presses Enter. It has its own
	// right, because it is much more than writing. It is answered once that is done. What is in the draft
	// reaches the AI only this way.
	DraftSend = "draft-send"
	// DraftAsk has DraftAskArgs, and asks those who may send the draft to do so. It sends nothing.
	DraftAsk = "draft-ask"
)

// Operations for comments on the sessions of the host, which the host keeps. CommentCounts and CommentList
// only read, and the others change the comments, which a role that can only watch must not. There is none
// for agents, and nothing of a comment reaches a terminal.
const (
	// CommentCounts is answered empty. From then on, the event CommentsChanged has the counts, now and
	// after every change.
	CommentCounts = "comment-counts"
	// CommentList has OfTerminal, and is answered with CommentThreads.
	CommentList = "comment-list"
	// CommentAdd has CommentAddArgs.
	CommentAdd = "comment-add"
	// CommentResolve has CommentResolveArgs.
	CommentResolve = "comment-resolve"
	// CommentDelete has CommentDeleteArgs.
	CommentDelete = "comment-delete"
)

// Operations for the screen of the host, on a connection with FeatureScreenOnly. Several can watch it at the
// same time, and one of them can have control. There is none for agents.
const (
	// ScreenOpen has no arguments. It starts to watch, and is answered with a ScreenState. The pictures
	// follow as wire.Screen frames, and ScreenChanged and ScreenPointers as events, until ScreenClose,
	// ScreenEnded, or the end of the connection.
	ScreenOpen  = "screen-open"
	ScreenClose = "screen-close"
	// ScreenAck has AckArgs, and is not answered. It counts the bytes of wire.ScreenPart.Data that have
	// arrived. The host ends the connection if there are more than it has sent.
	ScreenAck = "screen-ack"
	// ScreenPointer has ScreenPointerArgs, and is not answered. It shows the others where the user points.
	ScreenPointer = "screen-pointer"
	// ScreenControl has ScreenControlArgs, and takes control or gives it up. Whoever only watches must not
	// get its right.
	ScreenControl = "screen-control"
	// ScreenInput has ScreenInputArgs. It is refused unless the client has control.
	ScreenInput = "screen-input"

	// The next ones are for copying on one of the two computers and pasting on the other. They only do
	// something for the client that has control, while ScreenState.Clipboard is ClipOn. Each side only says
	// what kinds of things it has, see screen.ClipKind, and sends the contents when they are asked for. They
	// go in a stream like those of ports, which the client always opens, also for what the host receives.

	// ScreenClipOffer has ScreenClipArgs, and is not answered. It says what was copied on the client, and
	// goes in one order with ScreenInput: a key after it pastes that.
	ScreenClipOffer = "screen-clip-offer"
	// ScreenClipOpen has ScreenClipOpenArgs, and is answered with ScreenClipOpened once the stream may begin.
	ScreenClipOpen = "screen-clip-open"
	// ScreenClipRefuse has ScreenClipAskArgs, and is not answered. The client does not send what
	// ScreenClipWanted has asked for.
	ScreenClipRefuse = "screen-clip-refuse"
	// ScreenClipWindow and ScreenClipClose are like PortWindow and PortClose, in both directions.
	ScreenClipWindow = "screen-clip-window"
	ScreenClipClose  = "screen-clip-close"
)

// The values of ScreenState.Clipboard.
const (
	ClipOn = "on"
	// ClipOff means that the owner of the host has turned it off.
	ClipOff = "off"
	// ClipNotAllowed means that the dialog of the system for the screen did not allow it.
	ClipNotAllowed = "not-allowed"
)

// MaxScreenInputs is how many inputs a ScreenInput has at most.
const MaxScreenInputs = 64

// OwnerID is the ID of the person who uses the host. Every approved device is one of theirs.
const OwnerID = "owner"

// Person is who someone is. Until there are guests, everyone is the owner, and only the devices
// differ. The identities of guests fill this in.
type Person struct {
	// ID is the same on every device of a person.
	ID string `json:"id"`
	// Name is empty for the owner, whose devices are told apart by their names.
	Name string `json:"name,omitempty"`
}

// Someone is a device with someone who is connected to the host, or the app window of the host. What
// the receiver may not see is left out, also that there is something.
type Someone struct {
	// ID is the same for a device every time.
	ID     string `json:"id"`
	Person Person `json:"person"`
	Device string `json:"device"`
	// You is set for the receiver.
	You bool `json:"you,omitempty"`
	// Project is the one that is on display there, and Terminal the one that receives typing. Both are
	// empty if it is not known, or the user hides it.
	Project  string `json:"project,omitempty"`
	Terminal string `json:"terminal,omitempty"`
	// Typing is the terminal in which the user types now.
	Typing string `json:"typing,omitempty"`
	// CanFollow means that the receiver can follow the view of this one. It is not set for who follows the
	// receiver, also through others, because the views would send each other round in circles.
	CanFollow bool `json:"canFollow,omitempty"`
	// Follows is set for who follows the view of the receiver.
	Follows bool `json:"follows,omitempty"`
	// Scroll is how many lines Terminal is scrolled up from its bottom, only for who follows this one.
	Scroll int `json:"scroll,omitempty"`
}

// HostWindow is the ID of the app window of the host in Someone.
const HostWindow = "host"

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
	// OwnRefused means that the host does not take this computer for one of its owner, and OwnBlocked that the owner has removed
	// it there.
	OwnRefused Code = "own-refused"
	OwnBlocked Code = "own-blocked"
	// NotShared, Removed, and ClockWrong are only for guests: nothing is shared with them, the organization has removed
	// them, or a clock is wrong.
	NotShared  Code = "not-shared"
	Removed    Code = "removed"
	ClockWrong Code = "clock-wrong"
	// NoInternet is for a guest who comes over the internet where the owner has turned that off.
	NoInternet Code = "no-internet"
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
	// Behind means that an editor has to open the shared draft again, and DraftLong that the draft would
	// become too long.
	Behind    Code = "behind"
	DraftLong Code = "draft-long"
	// DraftChangedSince means that the draft is not what the sender saw, so nothing was sent.
	DraftChangedSince Code = "draft-changed"
	// Leftover means that the input of the CLI may hold other text, see DraftSendArgs.Empty.
	Leftover Code = "leftover"
	// ScreenNotSetUp means that the user of the host has not chosen a screen yet, and ScreenStopped that they
	// have stopped sharing, so that they have to allow it again.
	ScreenNotSetUp Code = "screen-not-set-up"
	ScreenStopped  Code = "screen-stopped"
	// ScreenLocked means that the screen is locked and cannot be shown because of that.
	ScreenLocked Code = "screen-locked"
	// ScreenFull means that too many watch already.
	ScreenFull Code = "screen-full"
	// ScreenNoControl means that the client does not have control, or not anymore.
	ScreenNoControl Code = "screen-no-control"
	// ScreenNoRelay means that the screen could only go through a relay that does not carry it.
	ScreenNoRelay Code = "screen-no-relay"
	// ScreenGone means that sharing has ended by itself, such as because the window was closed.
	ScreenGone Code = "screen-gone"
	// ScreenClipGone means that the clipboard has something else now, or that the client may not have it.
	ScreenClipGone Code = "screen-clip-gone"
)

type Error struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// SharedProject is what a guest learns about a project, in the event Projects. The names of the fields are those of
// session.Project. Whatever is added here reaches other people.
type SharedProject struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Terminals []SharedTerminal `json:"terminals"`
	// Role is what the guest may do there now, see access.Role.
	Role access.Role `json:"role"`
}

type SharedTerminal struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId"`
	Project   string         `json:"project"`
	Kind      session.Kind   `json:"kind"`
	Name      string         `json:"name"`
	Status    session.Status `json:"status"`
	// The others are only for access.Full, which needs them to type and to answer.
	Resumable  bool                  `json:"resumable,omitempty"`
	Controller string                `json:"controller,omitempty"`
	ConfirmID  string                `json:"confirmId,omitempty"`
	Question   *session.SendQuestion `json:"question,omitempty"`
}

// CertArgs has a certificate of an organization.
type CertArgs struct {
	Cert []byte `json:"cert"`
}

// Events.
const (
	// Refused has an Error, and is the first and last message to a guest who may not connect.
	Refused = "refused"
	// Approval has an ApprovalState. Every guest gets it, before anything else.
	Approval = "approval"
	// Projects has the list of projects, after every change.
	Projects = "projects"
	// Screen starts a terminal over. Its contents follow as output.
	Screen = "screen"
	Size   = "size"
	// End is the last event of a watch.
	End = "end"
	// PeopleChanged has People, the whole list that the receiver may see.
	PeopleChanged = "people"
	// ControlChanged has Controls, the whole list that concerns the receiver.
	ControlChanged = "control"
	// ControlNews has News, once.
	ControlNews = "control-news"
	// DraftChanged has a DraftState of a draft that the receiver has opened.
	DraftChanged = "draft"
	// CommentsChanged has CommentCountList, all of it that the receiver may see.
	CommentsChanged = "comments"
	// ScreenChanged has a ScreenState.
	ScreenChanged = "screen-state"
	// ScreenPointers has ScreenPointerList, all pointers of the others every time.
	ScreenPointers = "screen-pointers"
	// ScreenEnded has an Error that says why. No pictures follow until the client opens the screen again.
	ScreenEnded = "screen-ended"
	// ScreenOffered has a ScreenOffer. Only guests get it, on the connection for the terminals.
	ScreenOffered = "screen-offer"
	// ScreenClipCopied has ScreenClipCopiedOf: something was copied on the host.
	ScreenClipCopied = "screen-clip-copied"
	// ScreenClipWanted has ScreenClipWantedOf: a program on the host wants what the client has offered.
	ScreenClipWanted = "screen-clip-wanted"
)

// Control is a terminal that someone has control of, as the receiver may know it.
type Control struct {
	Terminal string `json:"terminal"`
	// Holder has control. Its name is empty for the owner.
	Holder Person `json:"holder"`
	// Yours is set if the receiver is that person.
	Yours bool `json:"yours,omitempty"`
	// MayTake means that the receiver can take control without asking.
	MayTake bool `json:"mayTake,omitempty"`
	// Request is set for the holder while Asker waits for an answer, see ControlAnswerArgs.
	Request string `json:"request,omitempty"`
	Asker   Person `json:"asker,omitzero"`
	// Asked is set for who waits for an answer.
	Asked bool `json:"asked,omitempty"`
}

// The kinds of News.
const (
	// NewsTaken means that By has taken control from the receiver.
	NewsTaken = "taken"
	// NewsGiven and NewsKept are the answers of By to the receiver, who had asked.
	NewsGiven = "given"
	NewsKept  = "kept"
	// NewsFree means that the receiver had asked, and can now type.
	NewsFree = "free"
	// NewsSendAsked means that By asks the receiver to send the shared draft of the terminal.
	NewsSendAsked = "send-asked"
)

// News tells a device what has happened to its control of a terminal, or to what it asked.
type News struct {
	Terminal string `json:"terminal"`
	Kind     string `json:"kind"`
	// By is who did it. Its name is empty for the owner.
	By Person `json:"by,omitzero"`
}

type (
	// DraftOpenArgs opens the shared draft of a terminal. Draft, Version, and Client are of an editor that
	// has had it open before, and wants to go on where it was.
	DraftOpenArgs struct {
		Terminal string `json:"terminal"`
		Draft    string `json:"draft,omitempty"`
		Version  int    `json:"version,omitempty"`
		Client   string `json:"client,omitempty"`
	}
	// DraftPushArgs has the changes of an editor since Version, and where its cursor is after them.
	DraftPushArgs struct {
		Terminal string `json:"terminal"`
		Draft    string `json:"draft"`
		Client   string `json:"client"`
		Version  int    `json:"version"`
		// Changes is the JSON of one ChangeSet of CodeMirror for each update, and empty to only move the
		// cursor. It is passed on as it is, all the way from the editor: in a Go string, half of a surrogate
		// pair would silently become another text.
		Changes []json.RawMessage `json:"changes"`
		Cursor  *DraftSelection   `json:"cursor,omitempty"`
	}
	// DraftSelection is a selection, in UTF-16 code units as CodeMirror counts them.
	DraftSelection struct {
		Anchor int `json:"anchor"`
		Head   int `json:"head"`
	}
	// DraftSendArgs sends the draft of a terminal. Version and Text are what the sender sees: the version of
	// their editor, and all of its text. If the draft is anything else, nothing is sent.
	DraftSendArgs struct {
		Terminal string `json:"terminal"`
		Draft    string `json:"draft"`
		Version  int    `json:"version"`
		Text     string `json:"text"`
		// Empty means that the sender has checked that the input of the CLI is empty, which is asked with the
		// error Leftover.
		Empty bool `json:"empty,omitempty"`
	}
	DraftAskArgs struct {
		Terminal string `json:"terminal"`
		Draft    string `json:"draft"`
	}
	// DraftRequest is someone who waits for a draft to be sent.
	DraftRequest struct {
		// Who is the ID of the Someone who asked.
		Who    string `json:"who"`
		Person Person `json:"person"`
		// You is set for the receiver.
		You bool `json:"you,omitempty"`
	}
	// DraftState is what has happened to a draft since the receiver was told last, or all of it.
	DraftState struct {
		Terminal string `json:"terminal"`
		// Draft is the ID of the draft. Another one than before means that it is another text.
		Draft string `json:"draft"`
		// Client is the ID of this editor, only in the answer to DraftOpen.
		Client string `json:"client,omitempty"`
		// Version is the one that the receiver has after this.
		Version int `json:"version"`
		// From is the version that Updates follow. The receiver skips the ones that it has, and opens the
		// draft again if it does not have From yet.
		From int `json:"from"`
		// Updates have to be received one at a time, see package shared.
		Updates []DraftUpdate `json:"updates"`
		// Text, if set, replaces all that the receiver has, and there are no updates.
		Text *string `json:"text,omitempty"`
		// Cursors has the cursors of all other editors at Version.
		Cursors []DraftCursor `json:"cursors"`
		// Asks has who waits for the draft to be sent, all of them every time.
		Asks []DraftRequest `json:"asks,omitempty"`
	}
	// DraftUpdate is one change of a draft. Client is the editor that made it, or "host".
	DraftUpdate struct {
		Client  string          `json:"client"`
		Changes json.RawMessage `json:"changes"`
	}
	// DraftCursor is where another editor is.
	DraftCursor struct {
		Client string `json:"client"`
		// Who is the ID of the Someone who has it, such as HostWindow.
		Who    string `json:"who"`
		Person Person `json:"person"`
		DraftSelection
	}
	// CommentCount is a terminal that has comments.
	CommentCount struct {
		Terminal string `json:"terminal"`
		// Open is how many threads are not resolved.
		Open int `json:"open"`
		// Version changes with every change of the comments of the terminal.
		Version uint64 `json:"version"`
	}
	// CommentCountList is the data of CommentsChanged.
	CommentCountList struct {
		Terminals []CommentCount `json:"terminals"`
	}
	// CommentThreads answers CommentList, the oldest thread first.
	CommentThreads struct {
		Threads []CommentThread `json:"threads"`
	}
	// CommentThread is a comment and its replies.
	CommentThread struct {
		ID string `json:"id"`
		// Quote is text of the terminal that the thread is about, or empty.
		Quote      string         `json:"quote,omitempty"`
		Resolved   bool           `json:"resolved,omitempty"`
		ResolvedBy *CommentWriter `json:"resolvedBy,omitempty"`
		Comments   []Comment      `json:"comments"`
	}
	// CommentWriter is who has done something with a comment.
	CommentWriter struct {
		// Person has the ID of who it is, and a name unless it is the owner.
		Person Person `json:"person"`
		// Device is the name of the device, or empty for the app window of the host.
		Device string `json:"device,omitempty"`
		// You is set for what was done on the device of the receiver.
		You bool `json:"you,omitempty"`
	}
	// Comment is one text of a thread. All of it is untrusted text.
	Comment struct {
		ID     string        `json:"id"`
		Author CommentWriter `json:"author"`
		// At is when it was written, on the clock of the host and in milliseconds.
		At   int64  `json:"at"`
		Text string `json:"text"`
		// Deleted is set for a first comment that was deleted while it had replies. It has no text.
		Deleted bool `json:"deleted,omitempty"`
		// MayDelete is set if the receiver can delete it: its own, or all of them for the owner.
		MayDelete bool `json:"mayDelete,omitempty"`
	}
	// CommentAddArgs starts a thread, or replies to Thread, and then has no Quote. See package shared for
	// the limits. The host ends the connection on text that is longer.
	CommentAddArgs struct {
		Terminal string `json:"terminal"`
		Thread   string `json:"thread,omitempty"`
		Quote    string `json:"quote,omitempty"`
		Text     string `json:"text"`
	}
	CommentResolveArgs struct {
		Terminal string `json:"terminal"`
		Thread   string `json:"thread"`
		Resolved bool   `json:"resolved"`
	}
	CommentDeleteArgs struct {
		Terminal string `json:"terminal"`
		Thread   string `json:"thread"`
		Comment  string `json:"comment"`
	}
	// ScreenState is who watches the screen, and what they can do.
	ScreenState struct {
		// Kind is "screen" or "window". A window was chosen by the user of the host.
		Kind string `json:"kind"`
		// CanControl means that the desktop of the host takes input, and the receiver may send it.
		CanControl bool `json:"canControl"`
		// Holder is the ID of the ScreenViewer that has control, or empty.
		Holder string `json:"holder,omitempty"`
		// Locked means that the screen of the host is locked.
		Locked  bool           `json:"locked,omitempty"`
		Viewers []ScreenViewer `json:"viewers"`
		// Clipboard says whether whoever has control can copy and paste between the two computers: ClipOn,
		// ClipOff, ClipNotAllowed, or empty if there is nothing to say, such as while a window is shared.
		Clipboard string `json:"clipboard,omitempty"`
	}
	// ScreenClipArgs says what was copied on the client.
	ScreenClipArgs struct {
		// Offer counts up from 1 on a connection.
		Offer int `json:"offer"`
		// Kinds has none if the client does not give it away.
		Kinds []string `json:"kinds"`
	}
	// ScreenClipCopiedOf is ScreenClipArgs for the host. After is the last offer of the client that came
	// before this. If the client has made another one since, that one is newer for both.
	ScreenClipCopiedOf struct {
		ScreenClipArgs
		After int `json:"after"`
	}
	ScreenClipWantedOf struct {
		// Ask is a number for ScreenClipOpen or ScreenClipRefuse.
		Ask   uint64 `json:"ask"`
		Offer int    `json:"offer"`
		Kind  string `json:"kind"`
	}
	ScreenClipAskArgs struct {
		Ask uint64 `json:"ask"`
	}
	// ScreenClipOpenArgs opens a stream. With Ask, the client sends what the host wants, and for files Count
	// and Size say how much that is. Otherwise, the host sends its Offer as Kind. Text and images are sent as
	// they are, and files as a tar archive.
	ScreenClipOpenArgs struct {
		Stream uint32 `json:"stream"`
		Ask    uint64 `json:"ask,omitempty"`
		Offer  int    `json:"offer,omitempty"`
		Kind   string `json:"kind,omitempty"`
		ScreenClipOpened
	}
	// ScreenClipOpened says how many files the sender has, and how many bytes.
	ScreenClipOpened struct {
		Count int   `json:"count,omitempty"`
		Size  int64 `json:"size,omitempty"`
		// Skipped counts the links and special files that are left out.
		Skipped int `json:"skipped,omitempty"`
	}
	// ScreenViewer is a device that watches.
	ScreenViewer struct {
		// ID is the same for a device every time.
		ID     string `json:"id"`
		Person Person `json:"person"`
		Device string `json:"device"`
		// You is set for the receiver.
		You bool `json:"you,omitempty"`
	}
	// ScreenPointerArgs says where the user points, as parts of the width and height of what is shown, from
	// 0 to 1. Away means nowhere.
	ScreenPointerArgs struct {
		X    float64 `json:"x"`
		Y    float64 `json:"y"`
		Away bool    `json:"away,omitempty"`
	}
	// ScreenPointerOf is where the user of a ScreenViewer points.
	ScreenPointerOf struct {
		ID string  `json:"id"`
		X  float64 `json:"x"`
		Y  float64 `json:"y"`
	}
	ScreenPointerList struct {
		Pointers []ScreenPointerOf `json:"pointers"`
	}
	ScreenControlArgs struct {
		// Take takes control, also from another device of the same person. Otherwise, it is given up.
		Take bool `json:"take"`
	}
	ScreenInputArgs struct {
		Inputs []ScreenInputOne `json:"inputs"`
	}
	// ScreenInputOne is one thing that was done with the mouse or the keyboard.
	ScreenInputOne struct {
		// Kind is "move", "button", "wheel", "key", or "release", which lets go of everything.
		Kind string `json:"kind"`
		// X and Y are where the mouse is, like in ScreenPointerArgs, or for "wheel" how many notches it was
		// turned to the right and down.
		X float64 `json:"x,omitempty"`
		Y float64 `json:"y,omitempty"`
		// Button is a MouseEvent.button, and Key a KeyboardEvent.code. The host decides what the key types.
		Button int    `json:"button,omitempty"`
		Key    string `json:"key,omitempty"`
		Down   bool   `json:"down,omitempty"`
	}
	// Controls is the data of ControlChanged.
	Controls struct {
		Terminals []Control `json:"terminals"`
	}
	// ControlAnswerArgs gives control of the terminal of a watch to who has asked, or keeps it. Request is
	// the one in Control, so that the answer cannot go to someone who has asked since.
	ControlAnswerArgs struct {
		Watch   uint32 `json:"watch"`
		Request string `json:"request"`
		Give    bool   `json:"give"`
	}
	// PresenceArgs says where the user of a client is. Both IDs are empty if the user is on another
	// computer, or has no terminals on display.
	PresenceArgs struct {
		Project  string `json:"project,omitempty"`
		Terminal string `json:"terminal,omitempty"`
		// Hide means that the user does not want others to see where they are.
		Hide bool `json:"hide,omitempty"`
		// Follow is the ID of the Someone on this computer whose view the user follows. Scroll is how many
		// lines Terminal is scrolled up from its bottom, which only those who follow the user are told. Both
		// are only sent to a host with FeatureFollow. Following changes nothing but what the user sees.
		Follow string `json:"follow,omitempty"`
		Scroll int    `json:"scroll,omitempty"`
	}
	// People is the data of PeopleChanged.
	People struct {
		People []Someone `json:"people"`
	}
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
	Folder = files.Folder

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

// ApprovalState tells a guest whether they have to wait for the owner, who sees the same code.
// It comes again and again until Waiting is false.
type ApprovalState struct {
	Waiting bool `json:"waiting"`
}

// ScreenOffer is what a guest may do with the screen of the host. It asks for that on a connection of its own, see
// FeatureScreenOnly.
type ScreenOffer struct {
	Watch   bool `json:"watch"`
	Control bool `json:"control"`
}

// Direct is for whoever came through a relay. Both say where they can be reached on the internet, and the one that
// asks then tries to connect there. For a guest, what goes through the relay stays open: without it, the other connection ends, because only the relay
// hears within seconds that somebody was removed, also if this computer does not reach the server.
const Direct = "direct"

// Places are the addresses of a computer on the internet, each with a port that was opened only for this.
type Places struct {
	Addresses []string `json:"addresses"`
}

// OwnJoin has OwnJoinArgs, and is answered with OwnJoined. It is the only request on a connection with the certificates of an
// organization, through its relay: a computer of the owner gets into the list of devices with it, without a code. The
// certificates say that both belong to the same member, and each side shows that its other key belongs to the same computer.
const OwnJoin = "own-join"

type OwnJoinArgs struct {
	// Key is the one that the client connects with from then on, and Proof is from wire.Conn.Vouch.
	Key   []byte `json:"key"`
	Proof []byte `json:"proof"`
	Name  string `json:"name"`
}

type OwnJoined struct {
	// Key is the one of the host.
	Key   []byte `json:"key"`
	Proof []byte `json:"proof"`
}

// Nearby has no arguments, and is answered with NearbyPlaces: where the host can be reached without a relay. A client must not
// send it to a host without FeatureNearby.
const Nearby = "nearby"

// NearbyPlaces are the addresses of a host in local networks and VPNs, and its port.
type NearbyPlaces struct {
	Addresses []string `json:"addresses"`
	Port      int      `json:"port"`
}
