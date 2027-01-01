package bot

import "foxterm/internal/domain/session"

// Launch says how to start an AI CLI for a chat.
type Launch struct {
	Kind session.Kind
	// Program is its path or name.
	Program      string
	Model, Mode  string
	Instructions string
	Folder       string
	// Conversation is the ID of the one to continue, or "". Told are the instructions that it was given before.
	Conversation, Told string
}

// Runner starts AI CLIs without a terminal.
type Runner interface {
	// Start returns at once. tell gets the events of the process, one after the other, until Exited. It may be called before
	// Start returns.
	Start(l Launch, tell func(Event)) (Process, error)
}

// Process is an AI CLI that waits for messages. None of the methods wait for it.
type Process interface {
	Pid() int
	// Send starts a turn. The one before it must have ended.
	Send(text string)
	// Answer is for the request of Wants with this ID. An ID that is not open does nothing.
	Answer(id string, allow bool)
	// Interrupt ends the turn. TurnEnded follows, unless the program does not listen.
	Interrupt()
	// Close lets the program end, and Kill ends it with everything that it has started. Exited follows.
	Close()
	Kill()
}

// Event is something that an AI CLI has told. It is one of the types below, which are the same for all of them.
type Event interface{ event() }

type (
	// Started is told when there is a conversation that can be continued later, and that knows the instructions of Launch.
	Started struct{ Conversation string }
	// Wrote has more of a text, and Finished has all of it. ID is the one of the text.
	Wrote    struct{ ID, Text string }
	Finished struct{ ID, Text string }
	// Tooled is a tool that is used, or that is further now.
	Tooled struct {
		ID   string
		Tool Tool
	}
	// Wants is a request that waits for Process.Answer. Tool is the ID of the tool, or "".
	Wants struct {
		ID, Tool string
		Request  Request
	}
	// Withdrawn means that a request needs no answer anymore.
	Withdrawn struct{ ID string }
	// Declined is a request of a kind that FoxTerm does not know, so that it was refused.
	Declined struct{ What string }
	// Ended is the end of a turn. Why is nil if it was done, and has ReasonStopped after Interrupt.
	Ended struct{ Why *Failure }
	// Exited is the last event. Why says what the program has complained about, if it ended by itself.
	Exited struct{ Why *Failure }
)

func (Started) event()   {}
func (Wrote) event()     {}
func (Finished) event()  {}
func (Tooled) event()    {}
func (Wants) event()     {}
func (Withdrawn) event() {}
func (Declined) event()  {}
func (Ended) event()     {}
func (Exited) event()    {}

// Reason is the kind of a failure, so that the page can say what to do about it.
type Reason string

const (
	ReasonStopped Reason = "stopped"
	// ReasonMissing means that the program is not installed.
	ReasonMissing Reason = "missing"
	// ReasonSignIn means that the user has to sign in to the AI CLI.
	ReasonSignIn Reason = "sign-in"
	// ReasonLimit means that the quota is used up.
	ReasonLimit Reason = "limit"
	// ReasonLost means that the conversation is gone.
	ReasonLost  Reason = "lost"
	ReasonOther Reason = "other"
	// ReasonDeclined is for a Note about Declined. The turn goes on.
	ReasonDeclined Reason = "declined"
)

// Failure is why a turn did not come to its end.
type Failure struct {
	Reason Reason
	// Text is what the AI CLI says, or "".
	Text string
}

func (f *Failure) Error() string { return f.Text }

// Chats keeps what was said in the chats of this computer. The IDs are the ones that FoxTerm has made.
type Chats interface {
	// Load returns no items for a chat without any.
	Load(chat string) ([]Item, error)
	Save(chat string, items []Item) error
	Delete(chat string) error
	// Folder returns the folder of a bot for chats without a project, and creates it.
	Folder(bot string) (string, error)
}
