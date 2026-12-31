package local

import (
	"strings"
	"testing"
)

func TestSoftwareVideo(t *testing.T) {
	ranks := softwareVideo([]string{"/dev/dri/renderD128", "/dev/dri/renderD129"}, "")
	for _, want := range []string{"vavp8dec:NONE", "msdkvp8dec:NONE", "varenderD129vp8dec:NONE"} {
		if !strings.Contains(","+ranks+",", ","+want+",") {
			t.Errorf("%s is not in %s", want, ranks)
		}
	}
	if strings.Contains(","+ranks, ",vp8dec:") {
		t.Errorf("the decoder without a GPU is off: %s", ranks)
	}
	cards := []string{"/dev/dri/renderD128", "/dev/dri/renderD129"}
	// GStreamer uses the last entry for an element.
	own := softwareVideo(cards, "vavp8dec:MAX")
	if own != ranks+",vavp8dec:MAX" {
		t.Errorf("the setting of the user does not win: %s", own)
	}
	for _, set := range []string{ranks, own} {
		if again := softwareVideo(cards, set); again != set {
			t.Errorf("it grows with each start: %s", again)
		}
	}
}
