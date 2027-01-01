//go:build !linux || server

package ui

import "github.com/wailsapp/wails/v3/pkg/application"

// disableKeyMenu does nothing: only WebKitGTK opens a menu that the page cannot prevent, and a server
// build has no window.
func disableKeyMenu(*application.WebviewWindow) {}

// fixSideButtons does nothing: only WebKitGTK takes the back and forward buttons of the mouse for the left one.
func fixSideButtons(*application.WebviewWindow) {}
