//go:build !linux

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// disableKeyMenu does nothing: only WebKitGTK opens a menu that the page cannot prevent.
func disableKeyMenu(*application.WebviewWindow) {}
