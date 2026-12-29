package access

import "time"

// Event is one line of the log. It has fields for who, where, and what, and none for what was typed or
// shown, so that this can never end up in the log.
type Event struct {
	Time time.Time `json:"time"`
	// Event says what happened, such as "connect".
	Event string `json:"event"`
	// Result is "ok", "refused", or more about what was done or why it did not work.
	Result string `json:"result"`
	// Person is "owner" until there are guests.
	Person   string `json:"person,omitempty"`
	Device   string `json:"device,omitempty"`
	DeviceID string `json:"deviceId,omitempty"`
	Address  string `json:"address,omitempty"`
	Project  string `json:"project,omitempty"`
	Terminal string `json:"terminal,omitempty"`
	// Port is the number of a port that was turned on or off. What goes through it is not logged.
	Port int `json:"port,omitempty"`
	// Editor is the editor that was connected, or that was refused.
	Editor string `json:"editor,omitempty"`
	// Other is the other person in what happened between two, such as a move of control of a terminal.
	Other string `json:"other,omitempty"`
	// Writers has who has changed a shared draft since it was sent last, when it is sent.
	Writers []string `json:"writers,omitempty"`
	// Via is "agent" if an agent on the device did it, not its user.
	Via string `json:"via,omitempty"`
	// Guest is set for what a member of an organization has done, and ProjectID and Role say more about it. They are not
	// written here: the log of the organization has no names of projects, see host.Sharing.
	Guest       *Guest `json:"-"`
	GuestDevice string `json:"-"`
	ProjectID   string `json:"-"`
	Role        Role   `json:"-"`
}

// Log keeps the events.
type Log interface {
	// Add writes an event. If that fails, the app goes on: access does not depend on the log.
	Add(Event)
	// Recent returns the last events, the newest first.
	Recent(limit int) ([]Event, error)
}
