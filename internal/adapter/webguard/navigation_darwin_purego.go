//go:build darwin && !cgo && !ios && !server

package webguard

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The app is built with cgo. A build without it, which is only used to check that the code compiles,
// does not restrict navigation.
func keepOnOwnPages(*application.WebviewWindow) {
	log.Print("this build does not keep the window on the pages of the app")
}
