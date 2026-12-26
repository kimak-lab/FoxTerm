package session

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// CheckDraft decides whether a text that was not typed at the keyboard may be typed into a session and
// submitted: the draft of an agent on another computer, and a shared draft. The text has to be trimmed.
func CheckDraft(k Kind, status Status, text string) error {
	if err := CheckInput(k, status, text); err != nil {
		return err
	}
	switch {
	case text == "/":
		return errors.New("Type the whole command. A draft cannot choose from the list of commands.")
	case !utf8.ValidString(text) || strings.ContainsAny(text, "\u2028\u2029") || DropHidden(text) != text:
		return errors.New("The text contains characters that the user could not see.")
	case strings.HasSuffix(text, `\`):
		return errors.New("The text ends with a backslash, so Enter would only start a new line.")
	case utf8.RuneCountInString(text) > MaxDraft:
		return errors.New("The text would be longer than 20,000 characters.")
	}
	return nil
}

// ErrLeftover means that the input of the CLI may hold text that FoxTerm cannot see, which would be sent
// as well.
var ErrLeftover = errors.New("There may be other text in the terminal, which would be sent as well. Clear it first.")

// CheckPersonSends says why a person cannot send a text now, in words for someone at the terminal.
func CheckPersonSends(status Status) error {
	switch status {
	case Permission:
		return errors.New("The session is waiting for a permission decision. Answer it in the terminal first.")
	case Question:
		return errors.New("The session is showing a question. Answer it in the terminal first.")
	case Confirm:
		return errors.New("A question about sending is open for this session. Answer it first.")
	case Working:
		return errors.New("The session is still working. Send once it is done.")
	case Starting:
		return errors.New("The session is not ready. It may be waiting for an answer in the terminal.")
	case Ended, Saved:
		return errors.New("The session is not running.")
	}
	return nil
}

// KeysFor returns what has to be typed for a text, without Enter.
func KeysFor(text string, bracketed bool) (string, error) {
	if bracketed {
		return PasteStart + text + PasteEnd, nil
	}
	if strings.ContainsAny(text, "\n\t") {
		return "", errors.New("The session does not accept text with several lines right now, because each line could be submitted.")
	}
	return text, nil
}
