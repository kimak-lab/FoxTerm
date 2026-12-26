// Command foxterm is a desktop app for interactive AI CLI sessions,
// and the MCP server that controls them.
package main

import (
	"embed"
	"log"
	"os"

	"foxterm/internal/bootstrap"
)

// version is set by release builds. A development build never updates itself.
var version = bootstrap.DevVersion

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/logo.png
var icon []byte

//go:embed build/release.pub
var releaseKey []byte

func main() {
	log.SetFlags(0)
	log.SetPrefix("foxterm: ")
	if err := bootstrap.Run(os.Args[1:], bootstrap.Build{Version: version, Assets: assets, Icon: icon, ReleaseKey: releaseKey}); err != nil {
		log.Fatal(err)
	}
}
