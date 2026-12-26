package lsp

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	u := url.URL{Scheme: "file"}
	if rest, ok := strings.CutPrefix(p, "//"); ok && runtime.GOOS == "windows" { // \\server\share
		host, share, _ := strings.Cut(rest, "/")
		u.Host, u.Path = host, "/"+share
	} else {
		if !strings.HasPrefix(p, "/") { // C:/folder
			p = "/" + p
		}
		u.Path = p
	}
	return u.String()
}

// pathOfURI returns the path that a file URI from a server stands for.
func pathOfURI(uri string) (string, bool) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Opaque != "" || u.Path == "" || strings.ContainsRune(u.Path, 0) || !utf8.ValidString(u.Path) {
		return "", false
	}
	p := u.Path
	switch {
	case u.Host != "" && !strings.EqualFold(u.Host, "localhost"):
		if runtime.GOOS != "windows" {
			return "", false
		}
		p = "//" + u.Host + p
	case runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':':
		p = p[1:]
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		return "", false
	}
	return filepath.Clean(p), true
}

// shorten cuts a text from outside to at most limit bytes, between two characters.
func shorten(text string, limit int) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "…"
}
