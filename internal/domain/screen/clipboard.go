package screen

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
)

// ClipKind is what a clipboard can hold for another computer. Everything else in it stays where it is.
type ClipKind string

const (
	ClipText ClipKind = "text"
	// ClipImage is a picture as PNG.
	ClipImage ClipKind = "image"
	// ClipFiles are files and folders. A clipboard only has their places, as a text/uri-list.
	ClipFiles ClipKind = "files"
)

// Max is how many bytes a clipboard gives or takes of a kind. For files, that is their list.
func (k ClipKind) Max() int {
	switch k {
	case ClipText, ClipFiles:
		return 1 << 20
	case ClipImage:
		return 32 << 20
	}
	return 0
}

// CleanKinds returns the kinds of a list that this version knows, each once. Files come alone: the text that
// file managers put next to them is only their places, which mean nothing on another computer.
func CleanKinds[K ~string](list []K) []ClipKind {
	out := []ClipKind{}
	for _, k := range []ClipKind{ClipFiles, ClipText, ClipImage} {
		if slices.Contains(list, K(k)) {
			if out = append(out, k); k == ClipFiles {
				break
			}
		}
	}
	return out
}

var (
	// ErrClipTooLarge means that something in a clipboard is larger than Max.
	ErrClipTooLarge = errors.New("This is too large for the clipboard of another computer.")
	// ErrClipGone means that a clipboard does not have it anymore.
	ErrClipGone = errors.New("The clipboard has something else now.")
	// ErrNoSpace means that files do not fit on the disk.
	ErrNoSpace = errors.New("There is not enough free space for these files.")
)

// Clipboard is the clipboard of a desktop.
type Clipboard interface {
	// Watch calls fn after another program has copied something, with the kinds that it has, which can be
	// none, until stop is called. fn must not wait. What Offer does is not told.
	Watch(fn func(kinds []ClipKind)) (stop func())
	// Read returns what the clipboard has now.
	Read(ctx context.Context, kind ClipKind) ([]byte, error)
	// Offer puts something into the clipboard without having it yet: give is called when a program asks for
	// it, which can be at once, more than once, and at the same time. An error of it means that nothing is
	// pasted. Without kinds, it takes back what it has offered, unless something else was copied since.
	Offer(kinds []ClipKind, give func(ctx context.Context, kind ClipKind) ([]byte, error)) error
}

// ClipFileSystem moves the files of a clipboard to another computer.
type ClipFileSystem interface {
	// Pack looks at the files of a text/uri-list, with everything in their folders.
	Pack(ctx context.Context, list []byte) (ClipPack, error)
	// Unpack writes what Write of a ClipPack has sent into a new folder that only this user can read, and
	// returns a text/uri-list of the files there. If it fails, nothing is left. It fails with ErrNoSpace, if
	// possible before anything is read.
	Unpack(ctx context.Context, r io.Reader, size int64) ([]byte, error)
	// HasSpace returns ErrNoSpace if files of this size do not fit.
	HasSpace(size int64) error
	// Clean deletes what Unpack has written long ago.
	Clean()
}

// ClipPack is files that are about to be sent.
type ClipPack struct {
	// Count is how many files there are, and Size how many bytes they have.
	Count int
	Size  int64
	// Skipped counts the links and special files that are left out.
	Skipped int
	Write   func(ctx context.Context, w io.Writer) error
}

// The types that programs know the contents of a clipboard by. The first one of a kind is the one to prefer.
var clipTypes = map[ClipKind][]string{
	ClipText:  {"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"},
	ClipImage: {"image/png"},
	ClipFiles: {"text/uri-list"},
}

// secretType is what password managers add to what they copy.
const secretType = "x-kde-passwordManagerHint"

// OfferTypes returns the types to offer kinds as.
func OfferTypes(kinds []ClipKind) (out []string) {
	for _, k := range kinds {
		for _, t := range clipTypes[k] {
			if t != "UTF8_STRING" { // the desktop adds it for the programs that need it
				out = append(out, t)
			}
		}
	}
	return out
}

// KindOf returns the kind of a type, or "".
func KindOf(mime string) ClipKind {
	for kind, types := range clipTypes {
		if slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, mime) }) {
			return kind
		}
	}
	return ""
}

// TypeOf returns the one of these types to read a kind as, or "".
func TypeOf(kind ClipKind, offered []string) string {
	for _, want := range clipTypes[kind] {
		if i := slices.IndexFunc(offered, func(t string) bool { return strings.EqualFold(t, want) }); i >= 0 {
			return offered[i]
		}
	}
	return ""
}

// KindsOf returns what a clipboard with these types has for another computer. That is nothing if a password
// manager has marked it as secret. files says whether its text/uri-list has files: a link can be there too.
func KindsOf(types []string, files func() bool) []ClipKind {
	if slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, secretType) }) {
		return []ClipKind{}
	}
	var out []ClipKind
	for _, t := range types {
		if k := KindOf(t); k != "" && (k != ClipFiles || files()) {
			out = append(out, k)
		}
	}
	return CleanKinds(out)
}

// CleanClip makes text from another computer safe for programs, which expect it to be UTF-8.
func CleanClip(kind ClipKind, data []byte) []byte {
	if kind == ClipText {
		return bytes.ToValidUTF8(data, []byte("\uFFFD"))
	}
	return data
}

// HasFiles reports whether a text/uri-list has files of this computer.
func HasFiles(list []byte) bool {
	for line := range strings.Lines(string(list)) {
		if strings.HasPrefix(strings.ToLower(line), "file:") {
			return true
		}
	}
	return false
}
