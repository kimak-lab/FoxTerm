//go:build server

package webguard

import "github.com/wailsapp/wails/v3/pkg/application"

const serverBuild = true

// keepOnOwnPages does nothing: the page is in the browser of the user.
func keepOnOwnPages(*application.WebviewWindow) {}
