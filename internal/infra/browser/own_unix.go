//go:build !windows

package browser

import "path/filepath"

// ownFolder is where a browser of Linux keeps the profiles of the user, or "" if that is not known.
func ownFolder(name string, env []string) string {
	config := envValue(env, "XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		home := envValue(env, "HOME")
		if !filepath.IsAbs(home) {
			return ""
		}
		config = filepath.Join(home, ".config")
	}
	switch name {
	case "Google Chrome":
		return filepath.Join(config, "google-chrome")
	case "Brave":
		return filepath.Join(config, "BraveSoftware", "Brave-Browser")
	}
	return ""
}
