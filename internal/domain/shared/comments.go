package shared

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Comments are what people write to each other about a session or a quote of it. They are kept until they
// are deleted, or their project is removed. Comments belong to a project and the name of a terminal,
// because a terminal gets another ID each time it is opened. So closing a terminal keeps them, and a new
// terminal with that name in the project shows them. Like the drafts, they are untrusted text.

// The limits. They keep the file and each answer about one terminal small.
const (
	// MaxCommentRunes and MaxQuoteRunes are the length of a comment and of its quote, in code points.
	MaxCommentRunes = 4000
	MaxQuoteRunes   = 2000
)

var (
	// ErrNoComment also means a thread that is not there.
	ErrNoComment   = errors.New("This comment has been deleted.")
	ErrNotYours    = errors.New("Only the writer of a comment, or the owner of the computer, can delete it.")
	ErrCommentSize = errors.New("A comment has 1 to 4,000 characters, and a quote at most 2,000.")
)

// Author is who has written a comment.
type Author struct {
	// Person is the same on every device of a person, and Name is empty for the owner of the computer.
	Person string `json:"person"`
	Name   string `json:"name,omitempty"`
	// Device and DeviceName are empty for the app window of the computer that keeps the comments.
	Device     string `json:"device,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
}

// Comment is one text of a thread.
type Comment struct {
	ID     string    `json:"id"`
	Author Author    `json:"author"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	// Deleted is set for a first comment that was deleted while it had replies. It has no text.
	Deleted bool `json:"deleted,omitempty"`
}

// Thread is a comment and its replies.
type Thread struct {
	ID string `json:"id"`
	// Quote is text of the terminal that the thread is about, or empty if it is about the session.
	Quote      string    `json:"quote,omitempty"`
	Resolved   bool      `json:"resolved,omitempty"`
	ResolvedBy *Author   `json:"resolvedBy,omitempty"`
	Comments   []Comment `json:"comments"`
}

// CommentKey says which session comments belong to.
type CommentKey struct {
	// Project is the ID of the project, and Terminal the name of the terminal.
	Project  string `json:"project"`
	Terminal string `json:"terminal"`
}

// Where returns the key of a terminal, or why its comments are not to be had. It is called while the
// comments are locked, so that a rename or removal cannot come in between.
type Where func() (CommentKey, error)

// CheckComment returns a comment and its quote as they are kept, or ErrCommentSize. A quote of a reply is
// dropped.
func CheckComment(thread, quote, text string) (string, string, error) {
	text, quote = cleanComment(text), cleanQuote(quote)
	if thread != "" {
		quote = ""
	}
	if text == "" || utf8.RuneCountInString(text) > MaxCommentRunes || utf8.RuneCountInString(quote) > MaxQuoteRunes {
		return "", "", ErrCommentSize
	}
	return quote, text, nil
}

// cleanComment makes line ends the same, and removes blank lines around the text. What cannot be seen in
// it stays, and is marked where it is shown.
func cleanComment(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "\uFFFD")
	return strings.TrimSpace(s)
}

// cleanQuote is like cleanComment, but keeps the indentation of the first line.
func cleanQuote(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "\uFFFD")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.Trim(s, "\n")
}
