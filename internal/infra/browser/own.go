package browser

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"foxterm/internal/domain/browser"
)

// The profiles that the user has made in the browser itself. FoxTerm reads which ones there are from the
// list that the browser keeps for its own profile menu, and nothing inside of them. To open one, it runs
// the browser as the user would: the browser that is open already takes the page. There is no
// --user-data-dir, and nothing that lets a program control it.

const (
	ownListFile = "Local State"
	// maxOwnList is far more than the list of a browser with many profiles.
	maxOwnList = 32 << 20
	maxOwnText = 200
)

// Own returns the profiles of the user in the browsers of found, in the order of the browser. One whose
// list cannot be read has none: it may never have been started. env is the environment of the app.
func Own(found []browser.Browser, env []string) []browser.OwnProfile {
	list := []browser.OwnProfile{}
	for _, b := range found {
		// The sandbox of a snap and a Flatpak keeps them in another place.
		if !b.Supported {
			continue
		}
		if folder := ownFolder(b.Name, env); folder != "" {
			list = append(list, ownIn(b, folder)...)
		}
	}
	return list
}

// ownIn reads the list of one browser.
func ownIn(b browser.Browser, folder string) []browser.OwnProfile {
	file, err := os.Open(filepath.Join(folder, ownListFile))
	if err != nil {
		return nil
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, maxOwnList))
	if err != nil {
		return nil
	}
	var state struct {
		Profile struct {
			LastUsed string   `json:"last_used"`
			Order    []string `json:"profiles_order"`
			Cache    map[string]struct {
				Name      string `json:"name"`
				Account   string `json:"user_name"`
				Ephemeral bool   `json:"is_ephemeral"`
				Omitted   bool   `json:"is_omitted_from_profile_list"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	if json.Unmarshal(body, &state) != nil {
		return nil
	}
	cache := state.Profile.Cache
	directories := slices.DeleteFunc(slices.Clone(state.Profile.Order), func(d string) bool { _, ok := cache[d]; return !ok })
	for _, d := range slices.Sorted(maps.Keys(cache)) {
		if !slices.Contains(directories, d) {
			directories = append(directories, d)
		}
	}
	var list []browser.OwnProfile
	seen := map[string]bool{}
	for _, d := range directories {
		p := cache[d]
		if seen[d] || p.Ephemeral || p.Omitted || !ownDirectory(folder, d) {
			continue
		}
		seen[d] = true
		name := ownText(p.Name)
		if name == "" {
			name = d
		}
		list = append(list, browser.OwnProfile{
			Browser: b.Name, Path: b.Path, Directory: d, Name: name, Account: ownText(p.Account),
			LastUsed: d == state.Profile.LastUsed,
		})
	}
	return list
}

// ownDirectory reports whether a profile is there. The browser would make a new one for a name that it
// does not know, or outside of its folder for a path.
func ownDirectory(folder, directory string) bool {
	if directory == "." || !filepath.IsLocal(directory) || filepath.Base(directory) != directory ||
		strings.ContainsFunc(directory, func(r rune) bool { return !unicode.IsPrint(r) || r == '"' }) {
		return false
	}
	info, err := os.Stat(filepath.Join(folder, directory))
	return err == nil && info.IsDir()
}

// ownText is a text of the list as the page shows it, on one line.
func ownText(text string) string {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, text))
	if runes := []rune(text); len(runes) > maxOwnText {
		return string(runes[:maxOwnText])
	}
	return text
}

// ownArguments are what the browser is started with to open one of these profiles.
func ownArguments(directory, address string) []string {
	args := []string{"--profile-directory=" + directory}
	if address != "" {
		// Nothing after "--" is an option.
		args = append(args, "--", address)
	}
	return args
}

// OpenOwn opens address, which ParseAddress must accept, with a profile of the user, or only a window of
// it without an address. found are the browsers of this computer now, and the profile has to be in one of
// them: the page can only choose from the list, so it cannot name another program or folder.
func OpenOwn(found []browser.Browser, path, directory, address string, env []string) error {
	if address != "" {
		parsed, err := browser.ParseAddress(address)
		if err != nil {
			return err
		}
		address = parsed
	}
	i := slices.IndexFunc(found, func(b browser.Browser) bool { return b.Path == path })
	if i < 0 {
		return browser.ErrNoOwnProfile
	}
	if !slices.ContainsFunc(Own(found[i:i+1], env), func(p browser.OwnProfile) bool { return p.Directory == directory }) {
		return browser.ErrNoOwnProfile
	}
	return run(found[i], ownArguments(directory, address), env)
}
