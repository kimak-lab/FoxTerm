//go:build !linux && !windows

package browser

// holds reports whether the process that the lock names is the browser of the profile. There is no
// cheap way to tell here, so any process of the user with its number counts.
func holds(int, string) bool { return true }
