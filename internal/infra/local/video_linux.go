package local

import (
	"os"
	"path/filepath"
	"strings"
)

// rankVar changes which elements GStreamer prefers. The last entry for an element counts, and names that do
// not exist are ignored.
const rankVar = "GST_PLUGIN_FEATURE_RANK"

// SetupVideo makes the web view decode the screens of other computers without the GPU. It has to be called
// before there is a web view, and after the environment for terminals was read, which this is not for.
//
// WebKitGTK takes a decoder of the GPU whenever there is one, also if the page asks for software, and does not
// try another one when it fails. The one for Intel fails there, although it works in GStreamer itself.
func SetupVideo() {
	cards, _ := filepath.Glob("/dev/dri/renderD*")
	os.Setenv(rankVar, softwareVideo(cards, os.Getenv(rankVar)))
}

// softwareVideo returns the ranks without the VP8 decoders of GPUs. What the user has set stays, and wins.
func softwareVideo(cards []string, set string) string {
	names := []string{"vavp8dec", "msdkvp8dec", "vaapivp8dec", "vaapidecodebin", "nvvp8dec", "nvvp8sldec", "v4l2vp8dec", "v4l2slvp8dec"}
	for _, card := range cards {
		// Only the first GPU has the short name above.
		names = append(names, "va"+filepath.Base(card)+"vp8dec")
	}
	ranks := strings.Join(names, ":NONE,") + ":NONE"
	switch {
	case set == "":
		return ranks
	case strings.HasPrefix(set, ranks): // from the app that started this one, such as after an update
		return set
	}
	return ranks + "," + set
}
