package procenv

import (
	"cmp"
	"os"
)

// The variables that FoxTerm sets or reads itself. Those of the system, such as PATH and HOME, are not here.
const (
	// ChildMarker marks processes that run inside a session.
	ChildMarker = "FOXTERM_CHILD"

	// These tell the Codex hook where to report. Its command must be the same for every session.
	HookSocketEnv = "FOXTERM_HOOK_SOCKET"
	HookIDEnv     = "FOXTERM_HOOK_ID"

	// InstanceEnv names the folder for the socket, the project list, and the settings, to run a separate instance.
	InstanceEnv = "FOXTERM_SOCKET"
	// BoardEnv set to 1 shows the boards of organizations.
	BoardEnv = "FOXTERM_BOARD"
	// DevLockEnv set to 1 locks a development build without an organization, as a release is.
	DevLockEnv = "FOXTERM_DEV_LOCK"

	// These are the paths of other claude and codex programs, unless the settings name one.
	ClaudeBinEnv = "CLAUDE_BIN"
	CodexBinEnv  = "CODEX_BIN"
)

// Instance is the name that keeps the data and the socket of one instance apart from those of another.
func Instance() string { return cmp.Or(os.Getenv(InstanceEnv), "foxterm") }

// Boards reports whether the boards of organizations show. They are not finished.
func Boards() bool { return os.Getenv(BoardEnv) == "1" }

// DevLock reports whether a development build asks for an organization too.
func DevLock() bool { return os.Getenv(DevLockEnv) == "1" }

// HookTarget returns where the Codex hook reports to, and for which session.
func HookTarget() (socket, id string) { return os.Getenv(HookSocketEnv), os.Getenv(HookIDEnv) }
