package wire

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Range has the versions of the protocol that an app understands.
type Range struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// Hello is the first message in each direction.
type Hello struct {
	Protocol Range `json:"protocol"`
	// App is the version of FoxTerm.
	App      string   `json:"app"`
	OS       string   `json:"os"`
	Features []string `json:"features"`
	// Name is what a guest calls their computer. Nothing confirms it, so it is only to show.
	Name string `json:"name,omitempty"`
}

// VersionError means that the apps have no version of the protocol in common.
type VersionError struct{ Mine, Theirs Hello }

// TheirsIsOld reports whether the other computer has to be updated, and not this one.
func (e *VersionError) TheirsIsOld() bool { return e.Theirs.Protocol.Max < e.Mine.Protocol.Min }

func (e *VersionError) Error() string {
	where := "this computer"
	if e.TheirsIsOld() {
		where = "the other computer"
	}
	return fmt.Sprintf("FoxTerm %s on this computer and %s on the other one do not work together. Update FoxTerm on %s.",
		e.Mine.App, e.Theirs.App, where)
}

// maxHello limits what is read before anything is known about the other side.
const maxHello = 16 << 10

// Greet is called by the client. It returns the version of the protocol to use.
func Greet(rw io.ReadWriter, mine Hello) (version int, host Hello, err error) {
	if err := NewWriter(rw, maxHello).JSON(mine); err != nil {
		return 0, Hello{}, err
	}
	if host, err = readHello(rw); err != nil {
		return 0, Hello{}, err
	}
	version, err = common(mine, host)
	return version, host, err
}

// Welcome is called by the host. It also answers a client that it does not work with, so that both
// computers can tell which one to update. The caller must close the connection after an error.
func Welcome(rw io.ReadWriter, mine Hello) (version int, client Hello, err error) {
	if client, err = readHello(rw); err != nil {
		return 0, Hello{}, err
	}
	if err := NewWriter(rw, maxHello).JSON(mine); err != nil {
		return 0, Hello{}, err
	}
	version, err = common(mine, client)
	return version, client, err
}

func readHello(r io.Reader) (h Hello, err error) {
	kind, body, err := NewReader(r, maxHello).Next()
	if err != nil {
		return Hello{}, err
	}
	// Unlike in other messages, unknown fields are fine: a later version may add some, and must still
	// be recognized as a later version.
	if kind != JSON || json.Unmarshal(body, &h) != nil || h.Protocol.Min < 1 || h.Protocol.Max < h.Protocol.Min {
		return Hello{}, errors.New("The other side did not start like FoxTerm does.")
	}
	return h, nil
}

func common(mine, theirs Hello) (int, error) {
	version := min(mine.Protocol.Max, theirs.Protocol.Max)
	if version < max(mine.Protocol.Min, theirs.Protocol.Min) {
		return 0, &VersionError{mine, theirs}
	}
	return version, nil
}
