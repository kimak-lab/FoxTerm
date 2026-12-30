// Package access decides what devices may do on this computer from elsewhere, and from which addresses.
//
// Package devices keeps the list of them. Only the app window may change any of it. Nothing here can be
// reached over MCP.
package access

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
)

const maxName = 64

// Role is what a device may do. A role that this version does not know may do nothing.
type Role string

// Owner is for the devices of the person who uses this computer.
const Owner Role = "owner"

// rights lists the operations of each role. Whatever is not listed is refused, so that a new
// operation is not open to anyone by accident.
var rights = map[Role][]string{
	Owner: {
		"projects", "watch", "unwatch", "input", "resize", "take-control", "confirm",
		"start", "open", "remove",
		"create-project", "rename-project", "change-folder", "move-project", "remove-project",
		"models", "defaults", "list-folder",
		// Where this computer is in local networks and VPNs. The device can see that in a shell too.
		"nearby",
		// This tells others where the user of the device is, and the device where they are. There is none
		// for agents.
		"presence",
		// Ask who has control of a terminal for it, and answer that. A role that can only watch must not get
		// them, and there is none for agents.
		"control-ask", "control-answer",
		// See the shared draft of a session, and write in it. A role that can only watch gets "draft-open"
		// and "draft-close", but not "draft-push". There is none for agents.
		"draft-open", "draft-push", "draft-close",
		// Type the shared draft into the terminal and press Enter, and ask for that. A role that only writes in
		// drafts gets "draft-ask", but not "draft-send". There is none for agents.
		"draft-send", "draft-ask",
		// Read the comments on sessions, and write them: add, resolve, and delete. A role that can only watch
		// gets "comment-counts" and "comment-list", but not the others. There is none for agents.
		"comment-counts", "comment-list",
		"comment-add", "comment-resolve", "comment-delete",
		// These read the folders and files of projects. There is none for agents, and a role that only
		// sees terminals must not get them: a whole project is much more than a screen.
		"files-list", "files-read", "files-more", "files-exist",
		// These reach whatever listens on the loopback of this computer. An owner can open a shell anyway,
		// so no other role may get them without another look at that.
		"port-on", "port-off", "port-open", "port-window", "port-close",
		// See the screen of this computer, and point at it for the others. A role that can only watch gets
		// these four once the owner can let it in, which there is nothing for yet. There is none for agents.
		"screen-open", "screen-close", "screen-ack", "screen-pointer",
		// Use the mouse and the keyboard of this computer, with everything that the owner can do there. A role
		// that can only watch must not get them.
		"screen-control", "screen-input",
		// Copy and paste between the two computers while it has control. The same is true for them.
		"screen-clip-offer", "screen-clip-open", "screen-clip-refuse", "screen-clip-window", "screen-clip-close",
		// Let an editor on the device open a project: run programs, use files, and reach the loopback. It is as
		// much as a shell, so no other role may get them, and there is none for agents. The owner must also have
		// allowed it for the device, see Device.Editors.
		"editor-check", "editor-on", "editor-open", "editor-window", "editor-close",
		// These also need the owner to allow agents on the device, see Agents.
		"agent-list", "agent-start", "agent-draft", "agent-submit", "agent-wait", "agent-read", "agent-stop",
	},
}

// Operations returns what a role may do.
func (r Role) Operations() []string { return rights[r] }

// AgentPrefix is what the operations for agents on a device start with.
const AgentPrefix = "agent-"

// EditorPrefix is what the operations of an editor on a device start with.
const EditorPrefix = "editor-"

// AgentMode says which projects the agents on a device may use. A mode that this version does not know
// is the same as AgentsOff.
type AgentMode string

const (
	AgentsOff    AgentMode = "off"
	AgentsChosen AgentMode = "chosen"
	// AgentsAll includes projects that are added later.
	AgentsAll AgentMode = "all"
)

// Agents is what the owner allows agents on a device. It decides where they may open sessions and
// which ones they see. It is not a sandbox: a session can reach files outside of its project.
//
// Without this, a device cannot tell its agents apart from its user, who may do everything.
type Agents struct {
	Mode AgentMode `json:"mode"`
	// Projects are only used by AgentsChosen.
	Projects []AgentProject `json:"projects,omitempty"`
	// SkipConfirm sends the prompts of the agents without asking the user. Versions that do not know it
	// ask, and drop it when they write the list.
	SkipConfirm bool `json:"skipConfirm,omitempty"`
}

// AgentProject is a project that the owner has chosen. An agent on this computer can move a project to
// another folder, so the choice only holds for the folder that the owner saw.
type AgentProject struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// Allows reports whether agents may use a project that is in a folder now.
func (a Agents) Allows(projectID, path string) bool {
	switch a.Mode {
	case AgentsAll:
		return true
	case AgentsChosen:
		return slices.Contains(a.Projects, AgentProject{projectID, path})
	}
	return false
}

// Device is a computer that the owner has approved.
type Device struct {
	// ID is a short form of the key, so a device that is approved again has the same one.
	ID    string            `json:"id"`
	Name  string            `json:"name"`
	Role  Role              `json:"role"`
	Key   ed25519.PublicKey `json:"key"`
	Added time.Time         `json:"added"`
	// Agents is off for a device that was just approved, also if it was approved before.
	Agents Agents `json:"agents,omitzero"`
	// Editors lets the editors on the device open projects here. It is off for a device that was just approved too.
	Editors bool `json:"editors,omitzero"`
	// Via is set for a device that nobody has approved here: it belongs to the same member of an organization as this computer.
	// It is in the list only as long as the organization says so.
	Via *Via `json:"via,omitempty"`
	// Seen is the Device of Via for a device that was approved here, once it has shown that. Only Blocked needs it.
	Seen string `json:"seen,omitempty"`
}

// InOrg returns the thumbprint of the key that the computer has for its organization, or "" if that is not known.
func (d Device) InOrg() string {
	if d.Via != nil {
		return d.Via.Device
	}
	return d.Seen
}

// Via is a computer as an organization knows it.
type Via struct {
	Guest
	// Device is the thumbprint of its key for the organization, which is not the key of Device.
	Device string `json:"device"`
}

// Blocked is a computer that the owner has removed. It cannot get into the list by itself again.
type Blocked struct {
	// ID is the one that the device had.
	ID   string `json:"id"`
	Name string `json:"name"`
	// InOrg is the InOrg that it had. With another key of its own, it is still the same computer.
	InOrg string    `json:"inOrg,omitempty"`
	At    time.Time `json:"at"`
}

// Can returns why the device may not do something, or nil if it may.
func (d Device) Can(op string) error {
	if !slices.Contains(d.Role.Operations(), op) {
		return ErrNoRight
	}
	if strings.HasPrefix(op, AgentPrefix) && d.Agents.Mode != AgentsChosen && d.Agents.Mode != AgentsAll {
		return ErrAgentsOff
	}
	if strings.HasPrefix(op, EditorPrefix) && !d.Editors {
		return ErrEditorsOff
	}
	return nil
}

// MayUse reports whether agents on the device may use a project that is in a folder now.
func (d Device) MayUse(projectID, path string) bool {
	return slices.Contains(d.Role.Operations(), AgentPrefix+"list") && d.Agents.Allows(projectID, path)
}

// SkipsConfirm reports whether prompts of agents on the device are sent without asking the user.
func (d Device) SkipsConfirm() bool {
	return d.Agents.SkipConfirm && d.Can(AgentPrefix+"submit") == nil
}

// DeviceID returns the ID of the device with a key.
func DeviceID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return strings.ToLower(base32.StdEncoding.EncodeToString(sum[:10]))
}

// CleanName makes a name safe to show and to log. The name that a device gives itself is only a
// suggestion, and can contain anything.
func CleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	runes := []rune(strings.TrimSpace(name))
	return strings.TrimSpace(string(runes[:min(len(runes), maxName)]))
}

var (
	// ErrUnknownDevice means that the owner has not approved the device, or has removed it.
	ErrUnknownDevice = errors.New("This device is not approved on the other computer.")
	// ErrNoRight means that the device may do other things, but not this.
	ErrNoRight = errors.New("This device may not do that on the other computer.")
	// ErrEditorsOff means that the owner has not allowed the editors on the device.
	ErrEditorsOff = errors.New("Editors on this device may not open projects of the other computer. There, open Settings > Remote access in FoxTerm and turn on Editors for this device.")
	// ErrAgentsOff means that the owner has not allowed agents on the device.
	ErrAgentsOff = errors.New("Agents on this device may not use the other computer.")
)
