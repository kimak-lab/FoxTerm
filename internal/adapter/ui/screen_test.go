package ui

import (
	"testing"

	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/locale"
)

func TestScreenMenu(t *testing.T) {
	one := host.ScreenWatcher{Name: "Laptop"}
	for want, s := range map[string]*host.ScreenSharing{
		"":                                      nil,
		"Stop sharing the window":               {Kind: "window"},
		"Stop sharing the screen with Laptop":   {Kind: "screen", Viewers: []host.ScreenWatcher{one}},
		"Stop sharing the screen with 2 others": {Kind: "screen", Viewers: []host.ScreenWatcher{one, one}},
	} {
		if got := screenMenu(locale.English, s); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
