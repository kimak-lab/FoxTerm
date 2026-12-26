package browser

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"foxterm/internal/session"
)

// A profile is a folder with everything that a browser keeps, so also the logins of the user. FoxTerm
// makes its own ones, and never opens, copies, or changes those of the user.
//
// Nothing here logs what is in a profile, or puts it in an error: even the names of its files tell which
// sites were visited.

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

const (
	listFile = "profiles.json"
	// profilesFolder has the folder of each profile, and nothing else.
	profilesFolder = "profiles"
	// deletedSuffix marks the folder of a profile that is being deleted.
	deletedSuffix = ".deleted"
	// personalMark is a file in the folder of a profile that has been used as personal. The list says so
	// too, but one edit of the list could take that back, and hand the logins to agents.
	personalMark = "FoxTerm-used-as-personal"

	maxProfileName = 64
)

// The ID is short, because the paths in a profile are long, and Windows limits them.
var profileID = regexp.MustCompile(`^[0-9a-f]{16}$`)

// Profiles are the profiles of one instance of FoxTerm. Only one process may use them, which the app
// makes sure of.
type Profiles struct {
	folder string

	mu   sync.Mutex
	list []Profile
	// held are the profiles whose browser FoxTerm controls, for an agent or the panel, or is starting.
	held map[string]bool
}

// OpenProfiles reads the profiles that are kept in folder, which is one of FoxTerm only, in its data
// folder. It creates it the first time.
//
// With a list that cannot be read it fails, and changes nothing: without the list there is no telling
// which folders are profiles.
func OpenProfiles(folder string) (*Profiles, error) {
	if !filepath.IsAbs(folder) {
		return nil, fmt.Errorf("The folder of the browser profiles must be an absolute path: %s", folder)
	}
	p := &Profiles{folder: folder}
	found, err := p.load()
	if err != nil {
		return nil, err
	}
	for _, dir := range []string{folder, p.profilesPath()} {
		// A link is refused before the folder that it leads to is changed.
		if err := realFolder(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if err := makePrivate(dir); err != nil {
			return nil, err
		}
	}
	if found {
		p.finishDeleting()
	}
	return p, nil
}

// List returns the profiles, the oldest first.
func (p *Profiles) List() []Profile {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.list)
}

// Get returns one profile.
func (p *Profiles) Get(id string) (Profile, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return Profile{}, false
	}
	return p.list[i], true
}

// Create makes a new, empty profile.
func (p *Profiles) Create(name string, kind Kind) (Profile, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	name, err := p.checkName(name, "")
	if err != nil {
		return Profile{}, err
	}
	if err := checkKind(kind); err != nil {
		return Profile{}, err
	}
	random := make([]byte, 8)
	rand.Read(random)
	profile := Profile{ID: hex.EncodeToString(random), Name: name, Kind: kind}
	root, err := p.openProfiles()
	if err != nil {
		return Profile{}, err
	}
	defer root.Close()
	if err := root.Mkdir(profile.ID, 0o700); err != nil {
		return Profile{}, fmt.Errorf("cannot create the folder of the profile: %w", err)
	}
	err = makePrivate(filepath.Join(p.profilesPath(), profile.ID))
	if err == nil {
		err = p.save(append(slices.Clone(p.list), profile))
	}
	if err != nil {
		// It is still empty, and Remove deletes nothing else.
		_ = root.Remove(profile.ID)
		return Profile{}, err
	}
	return profile, nil
}

// Rename changes the name of a profile. Its folder stays as it is.
func (p *Profiles) Rename(id, name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return err
	}
	name, err = p.checkName(name, id)
	if err != nil {
		return err
	}
	list := slices.Clone(p.list)
	list[i].Name = name
	return p.save(list)
}

// SetKind changes who a profile is for. One that has been used as personal cannot be for agents any
// more, and no profile can change while its browser is open.
func (p *Profiles) SetKind(id string, kind Kind) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return err
	}
	if err := checkKind(kind); err != nil {
		return err
	}
	if kind == p.list[i].Kind {
		return nil
	}
	if kind == ForAgents && p.list[i].OpenedAsPersonal {
		return ErrWasPersonal
	}
	root, exists, err := p.openProfile(id)
	if err != nil {
		return err
	}
	defer root.Close()
	if p.held[id] || exists && inUse(root, id) {
		return ErrInUse
	}
	list := slices.Clone(p.list)
	list[i].Kind = kind
	return p.save(list)
}

// Use returns the folder of a profile, to start a browser with, and is the only way to get it: it
// records first that a profile which is not for agents has been used as personal.
//
// The browser counts as open once it has locked the folder itself, shortly after it has started.
func (p *Profiles) Use(id string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return "", err
	}
	return p.use(i)
}

// use is Use for the profile at i. The caller holds mu.
func (p *Profiles) use(i int) (string, error) {
	id := p.list[i].ID
	root, exists, err := p.openProfile(id)
	if err != nil {
		return "", err
	}
	defer root.Close()
	folder := filepath.Join(p.profilesPath(), id)
	if !exists {
		// The user has deleted it by hand, so the profile starts empty again.
		if err := root.Mkdir(id, 0o700); err != nil {
			return "", fmt.Errorf("cannot create the folder of the profile: %w", err)
		}
		if err := makePrivate(folder); err != nil {
			return "", err
		}
	}
	if p.list[i].Kind != ForAgents && !p.list[i].OpenedAsPersonal {
		list := slices.Clone(p.list)
		list[i].OpenedAsPersonal = true
		if err := p.save(list); err != nil {
			return "", err
		}
	}
	if p.list[i].Kind != ForAgents || p.list[i].OpenedAsPersonal {
		mark, err := root.OpenFile(filepath.Join(id, personalMark), os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			err = mark.Close()
		}
		if err != nil {
			return "", fmt.Errorf("cannot record that the profile is used as a personal one: %w", err)
		}
	}
	return folder, nil
}

// holdForAgents is Use for the browser that agents control. It refuses a profile that is not for
// agents, and one whose browser is open, and keeps the profile from being changed or deleted until
// release, also while the browser has not locked it yet.
func (p *Profiles) holdForAgents(id string) (folder string, release func(), err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return "", nil, err
	}
	if !p.list[i].CanAllowAgents() {
		return "", nil, ErrWasPersonal
	}
	return p.hold(i)
}

// holdForPanel is holdForAgents for a profile that agents cannot use, for the panel of the app, which
// controls the browser too. Like Use, it records that the profile is a personal one.
func (p *Profiles) holdForPanel(id string) (folder string, release func(), err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return "", nil, err
	}
	return p.hold(i)
}

// hold is what holdForAgents and holdForPanel share. The caller holds mu.
func (p *Profiles) hold(i int) (folder string, release func(), err error) {
	id := p.list[i].ID
	root, exists, err := p.openProfile(id)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	if p.held[id] || exists && inUse(root, id) {
		return "", nil, ErrInUse
	}
	if folder, err = p.use(i); err != nil {
		return "", nil, err
	}
	if p.held == nil {
		p.held = map[string]bool{}
	}
	p.held[id] = true
	return folder, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.held, id)
	}, nil
}

// InUse reports whether the browser of a profile is open, also one that was started before FoxTerm was.
func (p *Profiles) InUse(id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.index(id); err != nil {
		return false, err
	}
	root, exists, err := p.openProfile(id)
	if err != nil {
		return false, err
	}
	defer root.Close()
	return p.held[id] || exists && inUse(root, id), nil
}

// Delete removes a profile with all of its logins. It is refused while the browser is open.
//
// The folder is first renamed. Windows refuses that while a program has a file in it open, so that a
// profile is never left half deleted.
func (p *Profiles) Delete(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i, err := p.index(id)
	if err != nil {
		return err
	}
	// Everything below goes through root, which no link can lead out of.
	root, exists, err := p.openProfile(id)
	if err != nil {
		return err
	}
	defer root.Close()
	if p.held[id] {
		return ErrInUse
	}
	deleted := id + deletedSuffix
	if exists {
		if inUse(root, id) {
			return ErrInUse
		}
		// Only there if FoxTerm ended while deleting, and the folder was made again since.
		_ = root.RemoveAll(deleted)
		if root.Rename(id, deleted) != nil {
			return errors.New("Nothing was deleted, because the folder of the profile cannot be moved. Close every program that uses it, then try again.")
		}
	}
	if err := p.save(slices.Delete(slices.Clone(p.list), i, i+1)); err != nil {
		if exists {
			err = errors.Join(err, root.Rename(deleted, id))
		}
		return err
	}
	// The error would name files of the profile.
	if root.RemoveAll(deleted) != nil {
		return ErrLeftovers
	}
	return nil
}

// finishDeleting completes what Delete could not. It deletes the files that were left, and puts back a
// folder whose profile is still in the list, because FoxTerm ended before the list was saved.
func (p *Profiles) finishDeleting() {
	root, err := p.openProfiles()
	if err != nil {
		return
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), deletedSuffix)
		if !ok || !profileID.MatchString(id) {
			continue
		}
		if _, err := p.index(id); err != nil {
			// What fails now is tried again the next time.
			_ = root.RemoveAll(e.Name())
		} else if _, err := root.Lstat(id); errors.Is(err, fs.ErrNotExist) {
			_ = root.Rename(e.Name(), id)
		}
	}
}

func (p *Profiles) profilesPath() string { return filepath.Join(p.folder, profilesFolder) }

// openProfiles opens the folder with the profiles. A link in place of it, or of the one above, would
// lead FoxTerm and the browser to folders that are not theirs.
func (p *Profiles) openProfiles() (*os.Root, error) {
	for _, dir := range []string{p.folder, p.profilesPath()} {
		if err := realFolder(dir); err != nil {
			return nil, err
		}
	}
	return os.OpenRoot(p.profilesPath())
}

// openProfile is openProfiles, and checks the folder of one profile. exists is false if it is not
// there. The caller closes root.
func (p *Profiles) openProfile(id string) (root *os.Root, exists bool, err error) {
	root, err = p.openProfiles()
	if err != nil {
		return nil, false, err
	}
	info, err := root.Lstat(id)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return root, false, nil
	case err == nil && !info.IsDir():
		err = notFolder(filepath.Join(p.profilesPath(), id))
	}
	if err != nil {
		root.Close()
		return nil, false, err
	}
	return root, true, nil
}

// realFolder reports why path is not a folder itself. A link to a folder is not one, and nor is a
// junction of Windows.
func realFolder(path string) error {
	info, err := os.Lstat(path)
	if err == nil && !info.IsDir() {
		return notFolder(path)
	}
	return err
}

func notFolder(path string) error {
	return fmt.Errorf("FoxTerm does not use this for browser profiles, because it is a link or a file, not a folder: %s", path)
}

// index returns the position of a profile in the list. The caller holds mu.
func (p *Profiles) index(id string) (int, error) {
	if i := slices.IndexFunc(p.list, func(profile Profile) bool { return profile.ID == id }); i >= 0 {
		return i, nil
	}
	return 0, ErrNoProfile
}

// checkName returns the name to keep. id is the profile that gets it, empty for a new one.
func (p *Profiles) checkName(name, id string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", errors.New("Enter a name for the profile.")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
		return "", errors.New("The name of a profile cannot contain control or other invisible characters.")
	case utf8.RuneCountInString(name) > maxProfileName:
		return "", fmt.Errorf("The name of a profile can have at most %d characters.", maxProfileName)
	case slices.ContainsFunc(p.list, func(o Profile) bool { return o.ID != id && strings.EqualFold(o.Name, name) }):
		return "", fmt.Errorf("There is already a profile with the name %s.", name)
	}
	return name, nil
}

func checkKind(kind Kind) error {
	if kind != Personal && kind != ForAgents {
		return fmt.Errorf("Unknown kind of profile: %s", kind)
	}
	return nil
}

// load reads the list. found is false if there is none yet.
func (p *Profiles) load() (found bool, err error) {
	path := filepath.Join(p.folder, listFile)
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("cannot read the list of browser profiles: %w", err)
	}
	if err := json.Unmarshal(body, &p.list); err != nil {
		return false, fmt.Errorf("The list of browser profiles is corrupt: %s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, profile := range p.list {
		// The ID becomes part of a path, and the path is deleted.
		if !profileID.MatchString(profile.ID) || seen[profile.ID] {
			return false, fmt.Errorf("The list of browser profiles is corrupt: %s", path)
		}
		seen[profile.ID] = true
	}
	for i := range p.list {
		if _, err := os.Lstat(filepath.Join(p.profilesPath(), p.list[i].ID, personalMark)); err == nil {
			p.list[i].OpenedAsPersonal = true
		}
	}
	return true, nil
}

// save writes the list, and keeps it only if that works. The caller holds mu.
func (p *Profiles) save(list []Profile) error {
	body, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := session.WriteFile(filepath.Join(p.folder, listFile), body); err != nil {
		return fmt.Errorf("cannot save the list of browser profiles: %w", err)
	}
	p.list = list
	return nil
}
