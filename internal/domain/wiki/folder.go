package wiki

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"foxterm/protocol/api"
)

const (
	// Manifest is a file next to the pages, with what the names of files cannot say.
	Manifest = "foxterm-wiki.json"
	// maxName is how many bytes the name of a file has. Windows has little room for a whole path.
	maxName = 80
)

type manifest struct {
	Version int            `json:"version"`
	Pages   []manifestPage `json:"pages"` // in the order of the tree
}

type manifestPage struct {
	Path  string `json:"path"`
	Title string `json:"title"`
}

// Export returns the pages as Markdown files. The pages below Deploy.md are in the folder Deploy. Links between pages work in
// the files.
func Export(pages map[string]api.WikiPage) []File {
	tree := Tree(pages)
	paths := map[string]string{} // without .md
	used := map[string]bool{strings.ToLower(Manifest): true}
	for _, p := range tree {
		dir := paths[p.Parent]
		name := FileName(p.Title)
		full := path.Join(dir, name)
		for n := 2; used[strings.ToLower(full)]; n++ {
			full = path.Join(dir, fmt.Sprintf("%s (%d)", name, n))
		}
		used[strings.ToLower(full)] = true
		paths[p.ID] = full
	}
	var list manifest
	list.Version = 1
	out := make([]File, 0, len(tree)+1)
	for _, p := range tree {
		file := paths[p.ID] + ".md"
		body := Links(p.Body, func(address string) string {
			id, rest := cutPage(address)
			if to, ok := paths[id]; ok {
				return relative(file, to+".md") + rest
			}
			return address
		})
		out = append(out, File{Path: file, Body: body})
		list.Pages = append(list.Pages, manifestPage{file, p.Title})
	}
	body, _ := json.MarshalIndent(list, "", "  ") // it only has text
	return append(out, File{Path: Manifest, Body: string(body) + "\n"})
}

// cutPage splits the address of a page into its ID and what follows, such as #part.
func cutPage(address string) (id, rest string) {
	id, ok := strings.CutPrefix(address, Scheme)
	if !ok {
		return "", ""
	}
	if i := strings.IndexByte(id, '#'); i >= 0 {
		return id[:i], id[i:]
	}
	return id, ""
}

// FileName makes a name for a file from a title, which every system can have.
func FileName(title string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return '-'
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, title)
	for len(name) > maxName {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" || name[0] == '.' { // others are hidden, and left out when they are read again
		name = "_" + name
	}
	// Windows has devices with these names, whatever comes behind a dot.
	first, rest, dot := strings.Cut(name, ".")
	switch upper := strings.ToUpper(strings.TrimSpace(first)); {
	case upper == "CON", upper == "PRN", upper == "AUX", upper == "NUL", upper == "CONIN$", upper == "CONOUT$",
		len([]rune(upper)) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && strings.ContainsRune("0123456789¹²³", []rune(upper)[3]):
		name = first + "_"
		if dot {
			name += "." + rest
		}
	}
	return name
}

// Import is what a folder would add to a wiki.
type Import struct {
	Pages   []api.NewWikiPage // a parent before its children, and those without one have Parent ""
	Skipped []File            // with the reason
}

// ReadFiles makes pages from files. depth is how many levels are above them, and id makes a new ID.
func ReadFiles(files []File, depth int, id func() string) Import {
	var out Import
	known := map[string]manifestPage{}
	order := map[string]int{}
	type page struct {
		api.NewWikiPage
		file string // "" for one that only a folder has
		path string
	}
	var list []*page
	at := map[string]*page{} // by path, without .md
	usable := map[string]File{}
	for _, f := range files {
		if f.Path == Manifest && f.Problem == "" {
			var m manifest
			if json.Unmarshal([]byte(f.Body), &m) == nil && m.Version == 1 {
				for i, p := range m.Pages {
					known[p.Path] = p
					order[strings.TrimSuffix(p.Path, path.Ext(p.Path))] = i + 1
				}
			}
			continue
		}
		body, ok := api.WikiBody(strings.TrimPrefix(f.Body, "\ufeff"))
		name := strings.TrimSuffix(f.Path, path.Ext(f.Path))
		_, twice := usable[name]
		switch {
		case f.Problem != "":
		case strings.Count(f.Path, "/")+1+depth > api.MaxWikiDepth:
			f.Problem = TooDeep
		case !ok:
			f.Problem = NoText
			if len(f.Body) > api.MaxWikiBody {
				f.Problem = TooLarge
			}
		case !namesOK(f.Path) || twice: // such as a.md and a.markdown
			f.Problem = BadName
		case len(usable) >= api.MaxWikiPages:
			f.Problem = TooMany
		}
		if f.Problem != "" {
			f.Body = ""
			out.Skipped = append(out.Skipped, f)
			continue
		}
		f.Body = body
		usable[name] = f
	}
	var add func(name string) *page
	add = func(name string) *page {
		if p := at[name]; p != nil {
			return p
		}
		f, isFile := usable[name]
		title, _ := api.WikiTitle(path.Base(name))
		if isFile {
			if t, ok := api.WikiTitle(known[f.Path].Title); ok {
				title = t
			}
		}
		p := &page{file: f.Path, path: name, NewWikiPage: api.NewWikiPage{ID: id(), Title: title, Body: f.Body}}
		if dir := path.Dir(name); dir != "." {
			p.Parent = add(dir).ID
		}
		at[name] = p
		list = append(list, p)
		return p
	}
	for name := range usable {
		add(name)
	}
	// The order of the manifest, and then by name. Comparing one level after the other puts a parent before its children.
	slices.SortFunc(list, func(a, b *page) int {
		x, y := strings.Split(a.path, "/"), strings.Split(b.path, "/")
		for i := range min(len(x), len(y)) {
			if x[i] == y[i] {
				continue
			}
			m, n := order[strings.Join(x[:i+1], "/")], order[strings.Join(y[:i+1], "/")]
			switch {
			case m > 0 && n > 0:
				return m - n
			case m > 0:
				return -1
			case n > 0:
				return 1
			}
			if c := strings.Compare(strings.ToLower(x[i]), strings.ToLower(y[i])); c != 0 {
				return c
			}
			return strings.Compare(x[i], y[i])
		}
		return len(x) - len(y)
	})
	find := func(name string) string {
		if to := at[name]; to != nil && to.file != "" {
			return to.ID
		}
		return ""
	}
	for _, p := range list {
		// An ID can be longer than the name of a file. A page that is too large by that keeps its links as they are.
		if body := Links(p.Body, func(address string) string { return toPage(address, p.file, find) }); len(body) <= api.MaxWikiBody {
			p.Body = body
		}
		out.Pages = append(out.Pages, p.NewWikiPage)
	}
	slices.SortFunc(out.Skipped, func(a, b File) int { return strings.Compare(a.Path, b.Path) })
	return out
}

func namesOK(file string) bool {
	for name := range strings.SplitSeq(strings.TrimSuffix(file, path.Ext(file)), "/") {
		if _, ok := api.WikiTitle(name); !ok {
			return false
		}
	}
	return true
}

// toPage returns the address of the page that a link of a file goes to, or the same address.
func toPage(address, file string, find func(name string) string) string {
	target, part, hasPart := strings.Cut(address, "#")
	ext := strings.ToLower(path.Ext(target))
	if ext != ".md" && ext != ".markdown" || strings.HasPrefix(target, "/") {
		return address
	}
	plain, err := url.PathUnescape(target)
	if err != nil {
		return address
	}
	if first, _, _ := strings.Cut(target, "/"); strings.Contains(first, ":") {
		return address // somewhere else
	}
	to := path.Join(path.Dir(file), plain)
	id := find(strings.TrimSuffix(to, path.Ext(to)))
	if id == "" {
		return address
	}
	if hasPart {
		part = "#" + part
	}
	return Scheme + id + part
}
