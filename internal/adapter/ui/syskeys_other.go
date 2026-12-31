//go:build !linux || server

package ui

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
)

// systemKeys returns nil: FoxTerm cannot get the keys that this system takes itself yet.
func systemKeys(application.Window) client.SystemKeys { return nil }
