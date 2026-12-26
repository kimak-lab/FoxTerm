// Package access decides which devices may use this computer from elsewhere, and keeps what that
// needs: the keys, the list of devices, and the log.
//
// Only the app window may change any of it. Nothing here can be reached over MCP.
package access

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"foxterm/internal/session"
)

const (
	devicesFile = "devices.json"
	hostKeyFile = "host.key"
	logFile     = "access.log"
	screenFile  = "screen.json"
	maxName     = 64
)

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
		// These also need the owner to allow agents on the device, see Agents.
		"agent-list", "agent-start", "agent-draft", "agent-submit", "agent-wait", "agent-read", "agent-stop",
	},
}

// AgentPrefix is what the operations for agents on a device start with.
const AgentPrefix = "agent-"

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
	// ErrAgentsOff means that the owner has not allowed agents on the device.
	ErrAgentsOff = errors.New("Agents on this device may not use the other computer.")
)

// Store has the devices and the key of this computer as a host. Every change is on disk before the
// method returns, so that a device that was removed stays removed whatever happens next.
type Store struct {
	folder string
	Log    *Log

	mu      sync.Mutex
	key     ed25519.PrivateKey
	devices []Device
	screen  screenChoice
	// screenSaved is false if the file does not have what screen says. screenHolds counts HoldScreen.
	screenSaved bool
	screenHolds int
	// screenSaving is held while the file is written. It is taken before mu.
	screenSaving sync.Mutex
}

// screenChoice is what the owner has decided about sharing the screen.
type screenChoice struct {
	// Stopped means that nobody can open it, until the owner allows it again.
	Stopped bool `json:"stopped"`
}

// Open reads the folder, and creates it with a new key the first time.
func Open(folder string) (*Store, error) {
	if err := makePrivate(folder); err != nil {
		return nil, err
	}
	key, err := loadKey(filepath.Join(folder, hostKeyFile))
	if err != nil {
		return nil, err
	}
	s := &Store{folder: folder, key: key, screenSaved: true, Log: openLog(filepath.Join(folder, logFile))}
	if body, err := os.ReadFile(filepath.Join(folder, screenFile)); !errors.Is(err, os.ErrNotExist) {
		s.screenSaved = err == nil && json.Unmarshal(body, &s.screen) == nil
		if !s.screenSaved {
			s.screen.Stopped = true // the owner may have stopped it
		}
	}
	body, err := os.ReadFile(filepath.Join(folder, devicesFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return nil, err
	}
	// Unlike for the settings, there is no safe guess for a list that cannot be read.
	if err := json.Unmarshal(body, &s.devices); err != nil {
		return nil, fmt.Errorf("the list of devices is corrupt: %w", err)
	}
	s.devices = slices.DeleteFunc(s.devices, func(d Device) bool {
		return len(d.Key) != ed25519.PublicKeySize || d.ID != DeviceID(d.Key)
	})
	return s, nil
}

// ScreenStopped reports whether the owner has stopped sharing the screen, and not allowed it again.
func (s *Store) ScreenStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen.Stopped
}

// HoldScreen stops sharing the screen at once. SetScreenStopped has to save it.
func (s *Store) HoldScreen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screenHolds++
	if !s.screen.Stopped {
		s.screen.Stopped, s.screenSaved = true, false
	}
}

// SetScreenStopped saves what the owner has decided. Stopping holds even if it cannot be saved.
func (s *Store) SetScreenStopped(stopped bool) error {
	if stopped {
		s.HoldScreen()
	}
	s.screenSaving.Lock()
	defer s.screenSaving.Unlock()
	s.mu.Lock()
	holds, done := s.screenHolds, s.screenSaved && s.screen.Stopped == stopped
	s.mu.Unlock()
	if done {
		return nil
	}
	next := screenChoice{Stopped: stopped}
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := WriteFile(filepath.Join(s.folder, screenFile), body); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !stopped && s.screenHolds != holds {
		s.screenSaved = false // the owner has stopped it meanwhile, which is saved next
		return nil
	}
	s.screen, s.screenSaved = next, true
	return nil
}

// Key returns the key that this computer proves itself with as a host.
func (s *Store) Key() ed25519.PrivateKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key
}

func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.devices)
}

// Device returns an approved device.
func (s *Store) Device(id string) (Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.devices, func(d Device) bool { return d.ID == id }); i >= 0 {
		return s.devices[i], true
	}
	return Device{}, false
}

// Can returns why a device may not do something, or nil if it may.
func (s *Store) Can(id, op string) error {
	d, ok := s.Device(id)
	if !ok {
		return ErrUnknownDevice
	}
	if !slices.Contains(rights[d.Role], op) {
		return ErrNoRight
	}
	if strings.HasPrefix(op, AgentPrefix) && d.Agents.Mode != AgentsChosen && d.Agents.Mode != AgentsAll {
		return ErrAgentsOff
	}
	return nil
}

// MayUse reports whether agents on a device may use a project that is in a folder now.
func (s *Store) MayUse(id, projectID, path string) bool {
	d, ok := s.Device(id)
	return ok && slices.Contains(rights[d.Role], AgentPrefix+"list") && d.Agents.Allows(projectID, path)
}

// SkipsConfirm reports whether prompts of agents on a device are sent without asking the user.
func (s *Store) SkipsConfirm(id string) bool {
	d, _ := s.Device(id)
	return d.Agents.SkipConfirm && s.Can(id, AgentPrefix+"submit") == nil
}

// SetAgents changes what agents on a device may use, and whether the user is asked about their prompts.
func (s *Store) SetAgents(id string, a Agents) error {
	switch a.Mode {
	case AgentsOff:
		a = Agents{Mode: AgentsOff} // so that the user is asked again if this is turned on later
	case AgentsAll:
		a.Projects = nil
	case AgentsChosen:
		if len(a.Projects) == 0 {
			return errors.New("Choose at least one project.")
		}
		a.Projects = slices.Clone(a.Projects)
	default:
		return fmt.Errorf("Unknown choice for agents: %s", a.Mode)
	}
	return s.change(func(list []Device) ([]Device, error) {
		i := slices.IndexFunc(list, func(d Device) bool { return d.ID == id })
		if i < 0 {
			return nil, errors.New("This device is no longer approved.")
		}
		list[i].Agents = a
		return list, nil
	})
}

// Add approves a device under the name that the owner chose.
func (s *Store) Add(key ed25519.PublicKey, name string) (Device, error) {
	if len(key) != ed25519.PublicKeySize {
		return Device{}, errors.New("not a key")
	}
	if name = CleanName(name); name == "" {
		return Device{}, errors.New("Enter a name for the device.")
	}
	d := Device{ID: DeviceID(key), Name: name, Role: Owner, Key: key, Added: time.Now().UTC().Truncate(time.Second)}
	return d, s.change(func(list []Device) ([]Device, error) {
		if slices.ContainsFunc(list, func(o Device) bool { return o.ID != d.ID && o.Name == name }) {
			return nil, fmt.Errorf("Another device is already called %q.", name)
		}
		return append(slices.DeleteFunc(list, func(o Device) bool { return o.ID == d.ID }), d), nil
	})
}

// Remove takes all rights from a device.
func (s *Store) Remove(id string) error {
	return s.change(func(list []Device) ([]Device, error) {
		return slices.DeleteFunc(list, func(d Device) bool { return d.ID == id }), nil
	})
}

// ReplaceKey gives this computer a new key and removes all devices, so that they have to be approved
// again.
func (s *Store) ReplaceKey() error {
	if err := s.change(func([]Device) ([]Device, error) { return nil, nil }); err != nil {
		return err
	}
	key, err := newKey(filepath.Join(s.folder, hostKeyFile))
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = key
	return nil
}

func (s *Store) change(fn func([]Device) ([]Device, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := fn(slices.Clone(s.devices))
	if err != nil {
		return err
	}
	if next == nil {
		next = []Device{}
	}
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := WriteFile(filepath.Join(s.folder, devicesFile), body); err != nil {
		return err
	}
	s.devices = next
	return nil
}

// WriteFile replaces a file in a folder of this package. Its contents survive a loss of power.
func WriteFile(path string, body []byte) error {
	if err := session.WriteFile(path, body); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(path))
}
