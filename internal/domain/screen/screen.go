// Package screen is what capturing a screen or a window of this computer as video needs, and sending mouse and
// keyboard input to it. It knows nothing about who watches, nor how a system does it.
package screen

import (
	"context"
	"errors"
)

// Kind is what is captured.
type Kind string

const (
	// Monitor is a whole screen.
	Monitor Kind = "screen"
	// Window is one window. Input is not limited to it.
	Window Kind = "window"
)

// Picture is one encoded picture of the video, in VP8.
type Picture struct {
	// Data must not be changed, because everyone who watches gets the same.
	Data []byte
	// Key means that the picture can be shown without the ones before it.
	Key bool
	// Width and Height are the size of the picture. Only the part of it from its upper left corner up to
	// ShownWidth and ShownHeight shows something: a window can come in a picture as large as the screen.
	Width, Height           int
	ShownWidth, ShownHeight int
}

// Errors of Open. Their text is for the user.
var (
	ErrNotSupported = errors.New("FoxTerm cannot share the screen on this system.")
	// ErrNotSetUp means that the user has to choose a screen first, see System.SetUp.
	ErrNotSetUp = errors.New("The screen is not set up yet.")
	// ErrRefused means that the user has closed the dialog of the system.
	ErrRefused = errors.New("Sharing was cancelled in the dialog of the system.")
	// ErrLocked means that the screen is locked, and that the system then shows it to nobody.
	ErrLocked = errors.New("The screen is locked.")
	// ErrEnded means that the system or its user has ended the capture.
	ErrEnded = errors.New("Sharing was ended by the system.")
	// ErrStopped means that no pictures come anymore, such as after another monitor was connected or the
	// scale was changed. The screen of SetUp can be opened again right away.
	ErrStopped = errors.New("The video of the screen has stopped.")
)

// Extension is the state of the GNOME Shell extension that keeps a locked screen visible to remote
// desktops. FoxTerm only looks at it, and never installs it or turns it on.
type Extension string

const (
	// ExtensionNone means that this desktop does not have such an extension.
	ExtensionNone    Extension = ""
	ExtensionMissing Extension = "missing"
	ExtensionOff     Extension = "off"
	ExtensionOn      Extension = "on"
)

// Status is what is known without asking the user or the system for a screen.
type Status struct {
	Supported bool `json:"supported"`
	// Problem says what is missing, such as a package, if it is not supported. It is for the user.
	Problem string `json:"problem"`
	// SetUp means that Open works without a dialog, see System.SetUp.
	SetUp bool `json:"setUp"`
	// Clipboard means that the user has also allowed the clipboard then.
	Clipboard bool      `json:"clipboard"`
	Locked    bool      `json:"locked"`
	Extension Extension `json:"extension"`
}

// System is a computer whose screen can be shared. Package screen in infra has the real one, and package
// screentest one for tests.
type System interface {
	Status(ctx context.Context) Status
	// SetUp asks the user with a dialog of the system for the screen that Open can open from then on
	// without one. It can take as long as the user does. control reports whether they have allowed input.
	SetUp(ctx context.Context) (control bool, err error)
	// Open starts a capture. With ask, the system asks its user with a dialog what to share now, which is
	// not kept. Without it, the screen of SetUp is opened, or ErrNotSetUp or ErrLocked is returned, and
	// never a dialog. A window is always asked for.
	Open(ctx context.Context, kind Kind, ask bool) (Capture, error)
	// Forget takes back what SetUp keeps to open the screen without a dialog.
	Forget() error
	// WatchLock calls fn after the screen was locked or unlocked, until stop is called.
	WatchLock(fn func(locked bool)) (stop func())
	// Lock locks the screen.
	Lock() error
	// KeepAwake keeps the screen from being locked because nobody uses the computer, until release is
	// called. It does not keep the user from locking it.
	KeepAwake() (release func(), err error)
}

// Capture is a screen or window that is being captured. All methods can be called at any time, also after
// it has ended.
type Capture interface {
	Kind() Kind
	// Pictures is closed when the capture has ended. Err then says why, and is nil after Close. A picture
	// that is not taken in time is dropped, and so are the ones after it until the next Key.
	Pictures() <-chan Picture
	Err() error
	// Refresh asks for a Key picture, which then comes soon. There are none at regular times, because they
	// are many times as large as the others.
	Refresh()
	// Hold stops making pictures while nobody can take them, and goes on with what the screen shows then.
	// So nothing has to be dropped that a later picture needs. A few can still come after it.
	Hold(on bool)
	// CanControl reports whether the user has allowed input in the dialog.
	CanControl() bool
	// Clipboard is the one of the desktop, or nil if the user has not allowed it, or if this is a window.
	Clipboard() Clipboard
	Input
	// Close ends the capture, and releases everything that Input has pressed.
	Close()
}

// Input sends input. Without CanControl, its methods do nothing.
type Input interface {
	// Move takes a place as parts of ShownWidth and ShownHeight, from 0 to 1.
	Move(x, y float64)
	Button(b Button, down bool)
	// Wheel turns the wheel by notches, to the right and down.
	Wheel(x, y float64)
	// Key takes a KeyboardEvent.code of a browser, such as "KeyA". The keyboard layout of this computer
	// decides what it types. Keys that are not known are ignored, and false is returned.
	Key(code string, down bool) bool
	// Release lets go of all keys and buttons that are pressed.
	Release()
}

// Button is a button of the mouse, with the numbers of MouseEvent.button.
type Button int

const (
	Left    Button = 0
	Middle  Button = 1
	Right   Button = 2
	Back    Button = 3
	Forward Button = 4
)
