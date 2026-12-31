package wiki

import (
	"path"
	"strings"
)

// Scheme is what a link to another page starts with. The ID of the page follows, which stays the same if it gets another
// name or place.
const Scheme = "wiki:"

// Links returns the text with other addresses in its links. change returns the address to use instead, or the same one. It is not
// asked about what only looks like a link in code.
func Links(body string, change func(address string) string) string {
	var out strings.Builder
	out.Grow(len(body))
	var part strings.Builder // lines that belong together, without code blocks
	flush := func() {
		out.WriteString(linksIn(part.String(), change))
		part.Reset()
	}
	fence := ""
	list, blank := false, true
	for line := range strings.Lines(body) {
		text := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		wide := indent >= 4 || strings.HasPrefix(line, "\t")
		mark := fenceOf(text)
		switch {
		case fence != "":
			out.WriteString(line)
			if mark != "" && mark[0] == fence[0] && len(mark) >= len(fence) && strings.Trim(text, mark[:1]) == "" {
				fence, blank = "", true
			}
			continue
		case mark != "" && (mark[0] == '~' || !strings.Contains(text[len(mark):], "`")) && (!wide || list || !blank):
			flush()
			fence = mark
			out.WriteString(line)
			continue
		case text == "":
			part.WriteString(line)
			flush()
			blank = true
			continue
		case wide && blank && !list:
			out.WriteString(line) // code by its indentation, which goes on
			continue
		}
		if isItem(text) && !wide {
			list = true
		} else if indent == 0 && blank {
			list = false
		}
		blank = false
		part.WriteString(line)
	}
	flush()
	return out.String()
}

// fenceOf returns the marks that a line starts or ends a code block with, or "".
func fenceOf(text string) string {
	for _, c := range []string{"`", "~"} {
		if n := len(text) - len(strings.TrimLeft(text, c)); n >= 3 {
			return text[:n]
		}
	}
	return ""
}

func isItem(text string) bool {
	if rest := strings.TrimLeft(text, "0123456789"); rest != text {
		return strings.HasPrefix(rest, ". ") || strings.HasPrefix(rest, ") ")
	}
	return strings.HasPrefix(text, "- ") || strings.HasPrefix(text, "* ") || strings.HasPrefix(text, "+ ")
}

func linksIn(s string, change func(string) string) string {
	var out strings.Builder
	done := 0
	replace := func(from, to int) {
		out.WriteString(s[done:from])
		out.WriteString(change(s[from:to]))
		done = to
	}
	start := true // of a line
	for i := 0; i < len(s); {
		if start {
			start = false
			if from, to, ok := definition(s[i:]); ok {
				replace(i+from, i+to)
				i += to
				continue
			}
		}
		switch s[i] {
		case '\n':
			start = true
			i++
		case '\\':
			i += 2
		case '`':
			n := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
			i += n
			if end := closing(s[i:], n); end >= 0 {
				i += end
			}
		case ']':
			i++
			if i >= len(s) || s[i] != '(' {
				continue
			}
			if from, to, ok := address(s[i+1:]); ok {
				replace(i+1+from, i+1+to)
				i += 1 + to
			}
		default:
			i++
		}
	}
	out.WriteString(s[done:])
	return out.String()
}

// closing returns where the code ends that has started with n marks, or -1.
func closing(s string, n int) int {
	for i := 0; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		m := len(s[i:]) - len(strings.TrimLeft(s[i:], "`"))
		if i += m; m == n {
			return i
		}
	}
	return -1
}

// address finds the one at the start of s, in a link or a definition.
func address(s string) (from, to int, ok bool) {
	from = len(s) - len(strings.TrimLeft(s, " \t"))
	if strings.HasPrefix(s[from:], "<") {
		from++
		n := strings.IndexAny(s[from:], ">\n")
		return from, from + max(n, 0), n > 0 && s[from+n] == '>'
	}
	open := 0
	for to = from; to < len(s); to++ {
		switch c := s[to]; {
		case c == '\\' && to+1 < len(s):
			to++
		case c <= ' ':
			return from, to, to > from
		case c == '(':
			open++
		case c == ')':
			if open == 0 {
				return from, to, to > from
			}
			open--
		}
	}
	return from, min(to, len(s)), to > from
}

// definition finds the address of a line such as [name]: address.
func definition(line string) (from, to int, ok bool) {
	line, _, _ = strings.Cut(line, "\n")
	text := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(text, "[") || len(line)-len(text) > 3 || strings.HasPrefix(text, "[^") {
		return 0, 0, false
	}
	name, rest, found := strings.Cut(text, "]:")
	if !found || strings.Contains(name, "]") || len(name) < 2 {
		return 0, 0, false
	}
	at := len(line) - len(rest)
	from, to, ok = address(rest)
	return at + from, at + to, ok
}

var escapes = strings.NewReplacer("%", "%25", " ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E", "#", "%23", "?", "%3F", `"`, "%22", `\`, "%5C")

// relative is the address of a file from another one.
func relative(from, to string) string {
	dir := path.Dir(from)
	up := ""
	for dir != "." && !strings.HasPrefix(to, dir+"/") {
		up += "../"
		dir = path.Dir(dir)
	}
	if dir != "." {
		to = strings.TrimPrefix(to, dir+"/")
	}
	out := up + escapes.Replace(to)
	// A colon could look like the scheme of an address.
	if first, _, _ := strings.Cut(out, "/"); strings.Contains(first, ":") {
		out = "./" + out
	}
	return out
}
