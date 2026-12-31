//go:build !server

package ui

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/ui/syskeys"
)

// systemKeys returns the keys that the desktop takes before a window gets them, or nil if this system has no way to
// get them.
func systemKeys(w application.Window) client.SystemKeys {
	return syskeys.New(application.InvokeAsync, w.NativeWindow)
}
