//go:build !server

package ui

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/ui/clipboard"
)

// Clipboard returns the clipboard of this computer, which is used only after Open, or nil if FoxTerm can copy
// nothing between two computers on this system.
func Clipboard() client.LocalClipboard { return clipboard.New(application.InvokeAsync) }
