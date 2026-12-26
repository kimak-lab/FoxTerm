//go:build !linux || server

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// disableKeyMenu does nothing: only WebKitGTK opens a menu that the page cannot prevent, and a server
// build has no window.
func disableKeyMenu(*application.WebviewWindow) {}
