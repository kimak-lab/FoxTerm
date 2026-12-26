package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// The directives of the built page, as in frontend/vite.config.ts. script-src also gets the hash of
// each inline script of the page, and nothing else.
var wantPolicy = map[string][]string{
	"default-src": {"'self'"},
	"script-src":  {"'self'"},
	"style-src":   {"'self'", "'unsafe-inline'"},
	"img-src":     {"'self'", "data:"},
	"connect-src": {"'self'"},
	"frame-src":   {"'none'"},
	"object-src":  {"'none'"},
	"base-uri":    {"'none'"},
	"form-action": {"'none'"},
}

var (
	policyTag     = regexp.MustCompile(`(?i)<meta\b[^>]*\bhttp-equiv\s*=\s*["']?content-security-policy[^>]*>`)
	policyContent = regexp.MustCompile(`(?i)\bcontent\s*=\s*"([^"]*)"`)
	// All that may come before the policy. It only covers what comes after it, so nothing here may load
	// or run anything, and browsers only look for it in the head.
	beforePolicy = regexp.MustCompile(`(?i)^\s*<!doctype html>\s*<html lang="[a-z-]+">\s*<head>\s*` +
		`(<meta charset="utf-8"\s*/?>\s*|<meta name="viewport" content="[^"<>]*"\s*/?>\s*|<title>[^<]*</title>\s*)*$`)
	// A policy does not stop a page from sending the window elsewhere.
	refresh       = regexp.MustCompile(`(?i)http-equiv\s*=\s*["']?\s*refresh`)
	scriptTag     = regexp.MustCompile(`(?i)<script\b`)
	scriptElement = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	sourceOfTag   = regexp.MustCompile(`(?i)(^|\s)src\s*=`)
)

// checkPolicy reports what is wrong with the Content Security Policy of a built page.
func checkPolicy(page string) error {
	// A browser hashes a script after it has turned its line endings into "\n".
	page = strings.ReplaceAll(page, "\r\n", "\n")

	tags := policyTag.FindAllStringIndex(page, -1)
	if len(tags) != 1 {
		return fmt.Errorf("the page has %d policies, want 1", len(tags))
	}
	at, end := tags[0][0], tags[0][1]
	if before := page[:at]; !beforePolicy.MatchString(before) {
		return fmt.Errorf("the page has something before the policy that it may not have:\n%s", before)
	}
	if refresh.MatchString(page) {
		return fmt.Errorf("the page sends the window elsewhere with a meta refresh")
	}

	content := policyContent.FindStringSubmatch(page[at:end])
	if content == nil {
		return fmt.Errorf("the policy has no content")
	}
	policy := map[string][]string{}
	for directive := range strings.SplitSeq(html.UnescapeString(content[1]), ";") {
		words := strings.Fields(directive)
		if len(words) == 0 {
			continue
		}
		if _, ok := policy[words[0]]; ok {
			return fmt.Errorf("%s is there twice, and browsers only use the first", words[0])
		}
		policy[words[0]] = words[1:]
	}

	want := maps.Clone(wantPolicy)
	scripts := scriptElement.FindAllStringSubmatch(page, -1)
	if len(scripts) != len(scriptTag.FindAllString(page, -1)) {
		return fmt.Errorf("cannot read every script of the page")
	}
	for _, script := range scripts {
		if sourceOfTag.MatchString(script[1]) {
			continue
		}
		sum := sha256.Sum256([]byte(script[2]))
		hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		want["script-src"] = append(slices.Clip(want["script-src"]), hash)
	}

	names := slices.Sorted(maps.Keys(want))
	if got := slices.Sorted(maps.Keys(policy)); !slices.Equal(got, names) {
		return fmt.Errorf("the policy has the directives %v, want %v", got, names)
	}
	for _, name := range names {
		got, sources := slices.Sorted(slices.Values(policy[name])), slices.Sorted(slices.Values(want[name]))
		if !slices.Equal(got, sources) {
			return fmt.Errorf("%s is %v, want %v", name, got, sources)
		}
	}
	return nil
}

func builtPage(t *testing.T) string {
	t.Helper()
	page, err := assets.ReadFile("frontend/dist/index.html")
	if err != nil {
		t.Fatalf("%v: build the frontend first", err)
	}
	return string(page)
}

// checkPages refuses other pages than index.html in the built frontend: they would have no policy.
func checkPages(dist fs.FS) error {
	return fs.WalkDir(dist, ".", func(name string, _ fs.DirEntry, err error) error {
		switch ext := strings.ToLower(path.Ext(name)); {
		case err != nil:
			return err
		case name != "index.html" && (ext == ".html" || ext == ".htm" || ext == ".xhtml"):
			return fmt.Errorf("%s is a page without the policy", name)
		}
		return nil
	})
}

// The app embeds the built page, so this checks the policy that users get.
func TestContentSecurityPolicy(t *testing.T) {
	if err := checkPolicy(builtPage(t)); err != nil {
		t.Errorf("frontend/dist/index.html: %v (build the frontend again if it is old)", err)
	}
}

// The check above must notice a policy that is weaker, or that no longer fits the page.
func TestContentSecurityPolicyCheck(t *testing.T) {
	page := builtPage(t)
	tag := policyTag.FindString(page)
	replace := func(old, new string) string { return strings.Replace(page, old, new, 1) }
	for name, changed := range map[string]string{
		"another inline script": replace("<script>", "<script>alert(1);"),
		"one more script":       replace("</body>", "<script>alert(1)</script></body>"),
		"unsafe-inline script":  replace("script-src 'self'", "script-src 'self' 'unsafe-inline'"),
		"unsafe-eval":           replace("script-src 'self'", "script-src 'self' 'unsafe-eval'"),
		"another source":        replace("connect-src 'self'", "connect-src 'self' https://example.com"),
		"a directive less":      replace("frame-src 'none'; ", ""),
		"a directive twice":     replace("default-src 'self'", "default-src *; default-src 'self'"),
		"no policy":             replace(tag, ""),
		"two policies":          replace(tag, tag+tag),
		"a commented policy":    replace(tag, "<!--"+tag+"-->"),
		"a script before it":    replace(tag, `<script src="/x.js"></script>`+tag),
		"an SVG before it":      replace(tag, `<svg onload="alert(1)"></svg>`+tag),
		"a body before it":      replace(tag, `<body onload="alert(1)">`+tag),
		"a handler before it":   replace("<head>", `<head onclick="alert(1)">`),
		"a refresh before it":   replace(tag, `<meta http-equiv="refresh" content="0;url=https://example.com">`+tag),
		"a refresh after it":    replace("</body>", `<meta http-equiv=refresh content="0;url=https://example.com"></body>`),
		"a policy in the body":  strings.Replace(replace(tag, ""), "</head>", "</head>"+tag, 1),
	} {
		switch {
		case changed == page:
			t.Errorf("%s: the page did not change, so this case checks nothing", name)
		case checkPolicy(changed) == nil:
			t.Errorf("%s: not noticed", name)
		}
	}
}

func TestNoOtherPages(t *testing.T) {
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPages(dist); err != nil {
		t.Errorf("frontend/dist: %v", err)
	}
	index := &fstest.MapFile{}
	if checkPages(fstest.MapFS{"index.html": index, "_app/a.js": index}) != nil {
		t.Error("index.html and a script: refused")
	}
	for _, name := range []string{"200.html", "help/index.html", "a.HTM", "a.xhtml"} {
		if checkPages(fstest.MapFS{"index.html": index, name: index}) == nil {
			t.Errorf("%s: not noticed", name)
		}
	}
}
