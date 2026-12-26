package files

import (
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The names of files that usually hold secrets, in lower case. They keep a secret from being shown
// by accident, for example while the screen is shared. They are not a security boundary: any file
// can hold secrets, and whoever can write in the project can copy one to another name.
var (
	secretNames = []string{
		".env", ".envrc", ".netrc", "_netrc", ".npmrc", ".pypirc", ".pgpass", ".htpasswd",
		".git-credentials", ".dockercfg", ".yarnrc.yml", ".credentials.json",
		"id_rsa", "id_dsa", "id_ecdsa", "id_ecdsa_sk", "id_ed25519", "id_ed25519_sk",
		"credentials", "credentials.json", "secrets.json", "secrets.toml", "secrets.yaml", "secrets.yml",
	}
	secretSuffixes = []string{
		".env", ".pem", ".key", ".p8", ".p12", ".pfx", ".ppk", ".jks", ".keystore", ".kdbx",
		".tfstate", ".tfvars",
	}
	// What editors and tools add to the name of a copy that they keep.
	backupSuffixes = []string{"~", ".bak", ".old", ".orig", ".backup", ".save"}
	// The last words of the names of .env files that are templates, meant to be shared.
	templateWords = []string{"example", "sample", "template", "dist"}
)

// isSecret reports whether a path, separated by "/", is that of a file that usually holds secrets.
func isSecret(p string) bool {
	p = strings.Map(fold, p)
	name, folder := path.Base(p), path.Base(path.Dir(p))
	// A copy holds the same secrets as the file.
	for trimmed := true; trimmed; {
		trimmed = false
		for _, s := range backupSuffixes {
			if rest, ok := strings.CutSuffix(name, s); ok {
				name, trimmed = rest, true
			}
		}
	}
	env := strings.HasPrefix(name, ".env")
	switch {
	case env && isTemplate(name):
		return false
	case slices.Contains(secretNames, name):
		return true
	case env && len(name) > 4 && strings.IndexByte("._-", name[4]) >= 0:
		return true
	case slices.ContainsFunc(secretSuffixes, func(s string) bool { return strings.HasSuffix(name, s) }):
		return true
	// Older states of Terraform have a number in their names.
	case strings.Contains(name, ".tfstate."):
		return true
	// The address of a remote in the configuration of Git can have a password or token.
	case name == "config" && strings.Contains("/"+p, "/.git/"):
		return true
	case folder == ".ssh":
		return !strings.HasSuffix(name, ".pub") && name != "known_hosts" && name != "authorized_keys" && name != "config"
	case folder == ".kube":
		return name == "config"
	case folder == ".docker":
		return name == "config.json"
	case folder == ".codex":
		return name == "auth.json"
	}
	return false
}

func isTemplate(name string) bool {
	i := strings.LastIndexAny(name, "._-")
	return i >= 0 && slices.Contains(templateWords, name[i+1:])
}

// fold gives one form to all the spellings that a system without case sensitivity can take for the
// same name. Lower case is not enough: "ſ" is also an "s" there.
func fold(r rune) rune {
	for f := r; ; {
		if f < utf8.RuneSelf {
			return unicode.ToLower(f)
		}
		if f = unicode.SimpleFold(f); f == r {
			return unicode.ToLower(r)
		}
	}
}

// coveredAsOpened reports whether an open file has to be covered, judging by what the system says
// that it and the folder of the project are really called. That is for Windows, where one file has
// more than one name, and links are followed when it is opened. It is covered if the system does not
// tell, or if it is not the file that was checked.
func coveredAsOpened(folder, file string, err error, resolved string) bool {
	return err != nil || !strings.EqualFold(file, strings.TrimSuffix(folder, "/")+"/"+resolved) || isSecret(file)
}
