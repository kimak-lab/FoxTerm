package screen

import "testing"

func TestKeys(t *testing.T) {
	seen := map[uint32]string{}
	for code, n := range keys {
		if n == 0 || n > 248 || seen[n] != "" {
			t.Errorf("%s has %d, like %q", code, n, seen[n])
		}
		seen[n] = code
	}
	for _, off := range []uint32{116, 142, 143, 205} { // power, sleep, wake up, suspend
		if seen[off] != "" {
			t.Errorf("%s turns the computer off", seen[off])
		}
	}
	for _, code := range []string{"KeyA", "Digit0", "F24", "Numpad5", "ArrowUp", "MetaLeft", "AltRight", "IntlBackslash", "Space", "Delete"} {
		if !KnownKey(code) {
			t.Errorf("%s is missing", code)
		}
	}
}
