package browser

import "path/filepath"

// ownFolder is where a browser of Windows keeps the profiles of the user, or "" if that is not known.
func ownFolder(name string, env []string) string {
	local := envValue(env, "LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return ""
	}
	switch name {
	case "Google Chrome":
		return filepath.Join(local, "Google", "Chrome", "User Data")
	case "Brave":
		return filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data")
	case "Microsoft Edge":
		return filepath.Join(local, "Microsoft", "Edge", "User Data")
	}
	return ""
}
