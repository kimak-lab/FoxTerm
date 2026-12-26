// Package browser is what the user is told and decides about the browser, its profiles, and which agents may use
// them.
package browser

import (
	"errors"
	"slices"
)

// Install is how a browser is installed.
type Install string

const (
	// Regular is a package of the system or an installer: all but the ones below.
	Regular Install = "regular"
	Snap    Install = "snap"
	Flatpak Install = "flatpak"
)

// Browser is a browser on this computer.
type Browser struct {
	Name string `json:"name"`
	// Path is the program to run.
	Path    string  `json:"path"`
	Install Install `json:"install"`
	// Supported is false for a snap and a Flatpak: their sandbox cannot reach the folders with the
	// profiles that FoxTerm keeps, so logins would be lost.
	Supported bool `json:"supported"`
}

// ErrNone means that there is no browser to run.
var ErrNone = errors.New("No supported browser was found. Install Google Chrome or Brave, or choose another program in the settings.")

// Kind says who a profile was made for.
type Kind string

const (
	// Personal is a profile that only the user uses.
	Personal Kind = "personal"
	// ForAgents is a profile that the user can allow agents to use.
	ForAgents Kind = "agents"
)

// Profile is one profile of FoxTerm.
type Profile struct {
	// ID is also the name of its folder. It is random, so that the name never becomes part of a path.
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind Kind   `json:"kind"`
	// OpenedAsPersonal is set for good once the browser has been started while the profile was not for
	// agents. It may hold logins that the user never meant for them.
	OpenedAsPersonal bool `json:"openedAsPersonal,omitempty"`
}

// CanAllowAgents reports whether the user can allow agents to use the profile. It does not say that the
// user has.
func (p Profile) CanAllowAgents() bool { return p.Kind == ForAgents && !p.OpenedAsPersonal }

var (
	// ErrNoProfile means that there is no profile with the ID.
	ErrNoProfile = errors.New("This browser profile no longer exists.")
	// ErrInUse means that the browser of the profile runs, or that it cannot be told that it does not.
	ErrInUse = errors.New("The browser of this profile is still open. Close it, then try again.")
	// ErrWasPersonal means that the profile can no longer be for agents.
	ErrWasPersonal = errors.New("This profile has been used as a personal one, so it cannot be for agents. Create a new profile for them.")
	// ErrLeftovers means that the profile is deleted, but not yet all of its files.
	ErrLeftovers = errors.New("The profile was removed, but some of its files could not be deleted. FoxTerm tries again when it next starts.")
)

// AllowedProject is a project that the user has chosen. An agent can move a project to another folder,
// so the choice only holds for the folder that the user saw.
type AllowedProject struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// Access is which projects of this computer may use one profile. The zero value is none.
type Access struct {
	// All includes projects that are added later, also ones that an agent adds.
	All bool `json:"all,omitempty"`
	// Projects are only used without All.
	Projects []AllowedProject `json:"projects,omitempty"`
}

// Allows reports whether a project that is in a folder now may use the profile.
func (a Access) Allows(projectID, path string) bool {
	return a.All || slices.Contains(a.Projects, AllowedProject{projectID, path})
}

// None reports whether no project may use the profile.
func (a Access) None() bool { return !a.All && len(a.Projects) == 0 }

// Takes reports whether next allows less than a does.
func (a Access) Takes(next Access) bool {
	if next.All {
		return false
	}
	return a.All || slices.ContainsFunc(a.Projects, func(p AllowedProject) bool { return !slices.Contains(next.Projects, p) })
}

// OwnProfile is a profile that the user made in the browser itself. FoxTerm keeps nothing in it, and only
// asks the browser to open a window with it.
type OwnProfile struct {
	// Browser is the name of the browser, and Path its program.
	Browser string `json:"browser"`
	Path    string `json:"path"`
	// Directory is the name of its folder, which the browser knows it by. Names can be the same.
	Directory string `json:"directory"`
	Name      string `json:"name"`
	// Account is the address that the profile is signed in to the browser with, or "".
	Account string `json:"account"`
	// LastUsed is set for the one that the user had open last in this browser.
	LastUsed bool `json:"lastUsed"`
}

// ErrNoOwnProfile means that the browser no longer has the profile.
var ErrNoOwnProfile = errors.New("This profile is no longer in your browser. Choose another one.")
