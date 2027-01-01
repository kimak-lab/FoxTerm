package botcli

import (
	"regexp"
	"strings"
)

// shellRE only has the folders of the system. A program elsewhere with the name of a shell could do anything.
var shellRE = regexp.MustCompile(`^(?:(?:/usr|/usr/local|/opt/homebrew)?/bin/)?(?:bash|zsh|sh|dash) -l?c `)

// unwrapShell returns the script of a command such as bash -lc 'npm test'. What does not have exactly this form is returned as it
// is, so that the user never reads something else than what runs.
func unwrapShell(command string) string {
	prefix := shellRE.FindString(command)
	if prefix == "" {
		return command
	}
	if script, ok := word(command[len(prefix):]); ok {
		return script
	}
	return command
}

// word returns what a shell makes of text, if that is one word in which it replaces nothing.
func word(text string) (string, bool) {
	var out strings.Builder
	for text != "" {
		switch c := text[0]; {
		case c == '\'':
			inner, rest, ok := strings.Cut(text[1:], "'")
			if !ok {
				return "", false
			}
			out.WriteString(inner)
			text = rest
		case c == '"':
			i := 1
			for ; i < len(text) && text[i] != '"'; i++ {
				switch {
				case text[i] == '$' || text[i] == '`' || text[i] == '!':
					return "", false
				case text[i] == '\\' && i+1 < len(text) && strings.IndexByte("\\\"$`", text[i+1]) >= 0:
					i++
				case text[i] == '\\' && i+1 < len(text) && text[i+1] == '\n':
					return "", false
				}
				out.WriteByte(text[i])
			}
			if i >= len(text) {
				return "", false
			}
			text = text[i+1:]
		case c == '\\' && len(text) > 1 && text[1] != '\n':
			out.WriteByte(text[1])
			text = text[2:]
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_-./:=,@%+", c) >= 0:
			out.WriteByte(c)
			text = text[1:]
		default:
			return "", false
		}
	}
	return out.String(), true
}
