package browser

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"foxterm/internal/session"
)

// A grant is what the user allows: the sessions of a project may use a profile, with every login in it.
// There is none until the user allows it in the app window, and only that may call Set.
//
// The list is a file in the folder of the profiles, which also holds the sites that agents may not open
// (see sites.go). A program that runs as the user, such as an agent
// that may write any file, can write it too. So the list is kept with a code (HMAC-SHA-256) of a key in
// another file, which is new every time the list is saved: a list that something else has written is not
// used, so writing the list alone allows nothing. This is not a boundary against a program that can run
// code as the user. That one can read the key and make the code, and can reach the profiles without
// FoxTerm at all. The list is read once, so changing the file does nothing while FoxTerm runs.

const (
	grantsFile    = "grants.json"
	grantsKeyFile = "grants.key"
	grantsKeySize = 32
)

const (
	warnDamaged = "The list of which agents may use a browser profile is damaged, or was changed outside FoxTerm. No agent may use a profile until you allow it again."
	warnUnread  = "The list of which agents may use a browser profile cannot be read, so no agent may use one."
)

var (
	// errNotAllowed means that the user has not allowed the session to use the profile.
	errNotAllowed = errors.New("The user has not allowed this session to use this browser profile.")
	errGone       = errors.New("One of the projects no longer exists. Check the list again.")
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

// takes reports whether next allows less than a does.
func (a Access) takes(next Access) bool {
	if next.All {
		return false
	}
	return a.All || slices.ContainsFunc(a.Projects, func(p AllowedProject) bool { return !slices.Contains(next.Projects, p) })
}

// Grants keeps what the user allows. Only one of them may use the folder of the profiles.
type Grants struct {
	profiles *Profiles
	folderOf func(projectID string) (string, bool)

	mu   sync.Mutex
	list map[string]Access // by the ID of the profile
	// warning says why the list on disk is not used.
	warning string
	// banned are the sites that agents may not open, as ParseSite returns them, and lost means that
	// what was on that list is not known.
	banned []string
	lost   bool
}

type grantsOnDisk struct {
	Profiles map[string]Access `json:"profiles"`
	Banned   []string          `json:"banned,omitempty"`
	Lost     bool              `json:"bannedLost,omitempty"`
	Code     []byte            `json:"code,omitempty"`
}

// OpenGrants reads what the user has allowed for the profiles. folderOf returns the folder that a
// project of this computer is in now, and false if there is no such project.
//
// folderOf is called by Set, Grant, Allowed, and by the bridge for a grant, so none of those may be
// called while holding a lock that folderOf takes.
//
// A list that cannot be used allows nothing, and Warning says why. What it refused is not known then, so
// every site is refused, until ResetBanned.
func OpenGrants(profiles *Profiles, folderOf func(projectID string) (string, bool)) *Grants {
	g := &Grants{profiles: profiles, folderOf: folderOf, list: map[string]Access{}}
	disk, err := g.load()
	switch {
	case errors.Is(err, errDamaged):
		g.warning, g.lost = warnDamaged, true
	case err != nil:
		g.warning, g.lost = warnUnread, true
	default:
		if disk.Profiles != nil {
			g.list = disk.Profiles
		}
		g.banned, g.lost = disk.Banned, disk.Lost
	}
	return g
}

var errDamaged = errors.New("the list of grants is damaged")

// load reads the file. Without one, and without a key, nothing has been saved yet.
func (g *Grants) load() (grantsOnDisk, error) {
	var disk, none grantsOnDisk
	body, err := os.ReadFile(filepath.Join(g.profiles.folder, grantsFile))
	if errors.Is(err, fs.ErrNotExist) {
		// A key without its list: something has deleted the list.
		switch _, err := os.Lstat(filepath.Join(g.profiles.folder, grantsKeyFile)); {
		case errors.Is(err, fs.ErrNotExist):
			return none, nil
		case err != nil:
			return none, err
		}
		return none, errDamaged
	} else if err != nil {
		return none, err
	}
	if json.Unmarshal(body, &disk) != nil {
		return none, errDamaged
	}
	key, err := os.ReadFile(filepath.Join(g.profiles.folder, grantsKeyFile))
	if errors.Is(err, fs.ErrNotExist) {
		return none, errDamaged
	} else if err != nil {
		return none, err
	}
	code, err := codeOf(key, disk)
	if err != nil || len(key) != grantsKeySize || !hmac.Equal(code, disk.Code) {
		return none, errDamaged
	}
	return disk, nil
}

// codeOf returns the code of what is in the file, apart from the code, which is written the same way
// every time.
func codeOf(key []byte, disk grantsOnDisk) ([]byte, error) {
	disk.Code = nil
	body, err := json.Marshal(disk)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return mac.Sum(nil), nil
}

// save writes the lists with a new key, so that what was there before cannot be put back by itself.
func (g *Grants) save(list map[string]Access, banned []string, lost bool) error {
	key := make([]byte, grantsKeySize)
	rand.Read(key)
	disk := grantsOnDisk{Profiles: list, Banned: banned, Lost: lost}
	code, err := codeOf(key, disk)
	if err != nil {
		return err
	}
	disk.Code = code
	body, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	// If only one of the two is written, the list allows nothing.
	if err := session.WriteFile(filepath.Join(g.profiles.folder, grantsKeyFile), key); err != nil {
		return err
	}
	return session.WriteFile(filepath.Join(g.profiles.folder, grantsFile), body)
}

// Warning says why nothing is allowed, although the user may have allowed something before. It is empty
// if all is well.
func (g *Grants) Warning() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.warning
}

// Access returns who may use a profile. It is none for a profile that can never be for agents, whatever
// the list says.
func (g *Grants) Access(profile string) Access {
	if p, ok := g.profiles.Get(profile); !ok || !p.CanAllowAgents() {
		return Access{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	a := g.list[profile]
	a.Projects = slices.Clone(a.Projects)
	return a
}

// Set changes who may use a profile. Only the app window may call it, for the user: nothing that an
// agent or another computer reaches. The paths in a are the ones that the user saw: a project that is
// somewhere else by now has to be chosen again.
//
// taken means that something that was allowed is not any more. The caller then has to cut off the agents
// that use the profile, also when there is an error: what is taken away is gone at once, even if it
// cannot be saved.
func (g *Grants) Set(profile string, a Access) (taken bool, err error) {
	next := Access{All: a.All}
	if !a.All {
		for _, p := range a.Projects {
			if !slices.Contains(next.Projects, p) {
				next.Projects = append(next.Projects, p)
			}
		}
	}
	// Before locking, because folderOf takes locks of its own.
	for _, p := range next.Projects {
		switch path, ok := g.folderOf(p.ID); {
		case !ok:
			return false, errGone
		case path != p.Path:
			return false, fmt.Errorf("The folder of a project has changed to %s. Check the list again.", path)
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if !next.None() {
		switch p, ok := g.profiles.Get(profile); {
		case !ok:
			return false, ErrNoProfile
		case !p.CanAllowAgents():
			return false, ErrWasPersonal
		}
	}
	before, had := g.list[profile]
	// Nothing to write, so that a warning about the list stays until the user allows something.
	if !had && next.None() {
		return false, nil
	}
	taken = before.takes(next)
	list := maps.Clone(g.list)
	// What is kept for a profile that is gone, or cannot be for agents, is dropped.
	maps.DeleteFunc(list, func(id string, _ Access) bool {
		p, ok := g.profiles.Get(id)
		return !ok || !p.CanAllowAgents()
	})
	if next.None() {
		delete(list, profile)
	} else {
		list[profile] = next
	}
	if err := g.save(list, g.banned, g.lost); err != nil {
		if !taken {
			return false, fmt.Errorf("Cannot save which agents may use the profile: %w", err)
		}
		g.list = list
		// Without the key, the list from before allows nothing when FoxTerm starts again.
		_ = os.Remove(filepath.Join(g.profiles.folder, grantsKeyFile))
		return true, fmt.Errorf("Those agents can no longer use the profile, but this could not be saved. Check the list when FoxTerm has started again: %w", err)
	}
	g.list, g.warning = list, ""
	return taken, nil
}

// Grant returns the proof that a session may use a profile, for Bridge.Open. This is the only way to
// make one, and it only does for what the user has allowed with Set:
//   - an AI CLI that was not opened by an agent on another computer,
//   - that runs in the folder of its project, where that one is now,
//   - with a project that the user has allowed for a profile that is for agents.
//
// The grant stops to stand as soon as one of these no longer holds.
func (g *Grants) Grant(profile string, i session.Info) (*Grant, error) {
	if i.Origin != nil || !i.Kind.IsAgent() {
		return nil, errNotAllowed
	}
	projectID := i.ProjectID
	path, ok := g.folderOf(projectID)
	// A project that has moved leaves its sessions in the folder that it had.
	if !ok || !filepath.IsAbs(path) || !inFolder(i.Cwd, path) {
		return nil, errNotAllowed
	}
	stands := func() bool {
		now, ok := g.folderOf(projectID)
		return ok && now == path && g.Access(profile).Allows(projectID, path)
	}
	if !stands() {
		return nil, errNotAllowed
	}
	return &Grant{profile: profile, holder: i.Address(), folder: path, stands: stands}, nil
}

// Allowed returns the profiles that a session may use, the oldest first.
func (g *Grants) Allowed(i session.Info) []Profile {
	return slices.DeleteFunc(g.profiles.List(), func(p Profile) bool {
		_, err := g.Grant(p.ID, i)
		return err != nil
	})
}

// inFolder reports whether a folder is another one, or inside it.
func inFolder(folder, of string) bool {
	rel, err := filepath.Rel(of, folder)
	return folder != "" && err == nil && (rel == "." || filepath.IsLocal(rel))
}

// Enforce cuts off every session whose grant no longer stands: after the user has taken something away,
// or after a project got another folder or was removed. The browser of such a profile is closed,
// because scripts that the agent has left in a page would go on running. Other sessions keep their
// access.
func (b *Bridge) Enforce() {
	b.mu.Lock()
	var sessions []*Session
	for s := range b.sessions {
		if s.why == "" {
			sessions = append(sessions, s)
		}
	}
	b.mu.Unlock()
	cut := map[string]bool{}
	for _, s := range sessions {
		if !s.grant.stands() {
			b.end(s, whyRevoked)
			cut[s.grant.profile] = true
		}
	}
	for profile := range cut {
		b.CloseBrowser(profile)
	}
}
