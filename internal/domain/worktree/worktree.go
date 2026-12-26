// Package worktree is what the user is told about the git worktrees that FoxTerm makes for new sessions.
package worktree

import (
	"errors"
	"time"
)

// Worktree is one that FoxTerm has made.
type Worktree struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	// Repo is the folder of the repository that it was made from.
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	// Base is the commit that the branch started at.
	Base    string    `json:"base"`
	Created time.Time `json:"created"`
	// Subfolder is where the folder of the project is in the repository, or "".
	Subfolder string `json:"subfolder,omitempty"`
	// Removing means that FoxTerm has started to remove it. It may then be partly gone.
	Removing bool `json:"removing,omitempty"`
}

// Repo is a repository of a project that a worktree can be made from.
type Repo struct {
	// Path is the top folder of the repository.
	Path string `json:"path"`
	Name string `json:"name"`
	// Subfolder is where the folder of the project is in it, or "".
	Subfolder string `json:"subfolder"`
}

// Repos is what a project offers for a new worktree.
type Repos struct {
	Repos []Repo `json:"repos"`
	// Problem says why none can be made although the folder has a repository, or "".
	Problem string `json:"problem"`
}

// List is what a removal would delete, of one kind.
type List struct {
	// Names has the first ones, and Count how many there are.
	Names []string `json:"names"`
	Count int      `json:"count"`
}

// State is what the user is told before a worktree is removed.
type State struct {
	Worktree Worktree `json:"worktree"`
	// Missing means that the folder is not there anymore.
	Missing bool `json:"missing"`
	// Partial means that an earlier removal has failed half way. Left has what is still there.
	Partial bool `json:"partial"`
	// Locked means that "git worktree lock" protects it. It is then not removed.
	Locked bool `json:"locked"`
	// Changed has committed files with changes, Untracked new files, and Ignored what Git ignores.
	Changed   List `json:"changed"`
	Untracked List `json:"untracked"`
	Ignored   List `json:"ignored"`
	// Hidden has files that are marked so that Git does not show their changes.
	Hidden List `json:"hidden"`
	// Detached has commits that are only reachable from here, so that they are lost. Commits has the ones
	// that only the branch has: they stay unless the branch is deleted too.
	Detached List `json:"detached"`
	Commits  List `json:"commits"`
	// Unchecked has submodules and repositories inside, whose work cannot be checked.
	Unchecked List `json:"unchecked"`
	Left      List `json:"left"`
	// Seen identifies all of this. Remove only removes what still is like that.
	Seen string `json:"seen"`
}

// ErrChanged is returned by Remove when the worktree is not as the user saw it.
var ErrChanged = errors.New("The worktree has changed since you looked at it. Nothing was removed. Look again.")

// Branch is the branch of a worktree that was removed. It is still there.
type Branch struct {
	// ID is the one of the removed worktree.
	ID   string `json:"id"`
	Repo string `json:"repo"`
	Name string `json:"name"`
	// Tip is its commit when the user was asked, and Commits are the ones that only it has.
	Tip     string `json:"tip"`
	Commits List   `json:"commits"`
}

// MaxNames is how many names of a list are shown. The rest is counted.
const MaxNames = 20

// Add adds a name.
func (l *List) Add(name string) {
	l.Count++
	if len(l.Names) < MaxNames {
		l.Names = append(l.Names, name)
	}
}

// Entry is one worktree in the list of the user.
type Entry struct {
	Worktree
	// Project is the name of its project, or "" if that was removed.
	Project string `json:"project"`
	Missing bool   `json:"missing"`
	// Terminals are those in it, as project/terminal, and Running those of them that run.
	Terminals []string `json:"terminals"`
	Running   []string `json:"running"`
}

// Report is the State of a worktree together with its terminals.
type Report struct {
	State
	// Running are the terminals that run in it. It is not removed while there are any.
	Running []string `json:"running"`
	// Closed are the ones that do not run. They stay, and open in the folder of the repository afterwards.
	Closed []string `json:"closed"`
}
