package session

import (
	"errors"
	"fmt"
	"strings"
)

// Guards that keep permission dialogs answered by a human in the app window. They only apply
// to input from MCP. They prevent accidents and are not a security boundary: a process with
// shell access can still find another way.

type keySeq struct {
	name, normal string
	// app is used while the program has application cursor keys mode enabled.
	app string
}

var keys = []keySeq{
	{name: "Enter", normal: "\r"},
	{name: "Escape", normal: "\x1b"},
	{name: "Up", normal: "\x1b[A", app: "\x1bOA"},
	{name: "Down", normal: "\x1b[B", app: "\x1bOB"},
	{name: "Right", normal: "\x1b[C", app: "\x1bOC"},
	{name: "Left", normal: "\x1b[D", app: "\x1bOD"},
	{name: "Tab", normal: "\t"},
	{name: "Space", normal: " "},
	{name: "Backspace", normal: "\x7f"},
	{name: "PageUp", normal: "\x1b[5~"},
	{name: "PageDown", normal: "\x1b[6~"},
	{name: "Ctrl+C", normal: "\x03"},
	{name: "Ctrl+O", normal: "\x0f"},
	{name: "1", normal: "1"}, {name: "2", normal: "2"}, {name: "3", normal: "3"},
	{name: "4", normal: "4"}, {name: "5", normal: "5"}, {name: "6", normal: "6"},
	{name: "7", normal: "7"}, {name: "8", normal: "8"}, {name: "9", normal: "9"},
}

// KeyNames returns all keys that may be pressed over MCP.
func KeyNames() []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.name
	}
	return out
}

func findKey(name string) (keySeq, bool) {
	for _, k := range keys {
		if k.name == name {
			return k, true
		}
	}
	return keySeq{}, false
}

var blockedCommands = []string{
	"/permissions", "/allowed-tools", "/config", "/settings", "/sandbox", "/add-dir", "/login", "/logout",
}

func needsHuman(s Status) error {
	switch s {
	case Permission:
		return errors.New("The session is waiting for a permission decision. Only the user may answer it.")
	case Starting:
		return errors.New("The session is not ready, possibly waiting on a folder trust or login dialog. Only the user may answer it.")
	case Ended, Saved:
		return errors.New("The session is not running. Reopen it with the resume tool.")
	}
	return nil
}

func checkSend(s Status, text string) error {
	if err := needsHuman(s); err != nil {
		return err
	}
	switch s {
	case Working:
		return errors.New("The session is still working. Call wait first, or key Escape to interrupt it.")
	case Question:
		return errors.New("The session is showing a multiple-choice question. Answer it with the key tool.")
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return errors.New("The text is empty.")
	}
	if strings.ContainsFunc(text, func(r rune) bool {
		return r < 0x20 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f
	}) {
		return errors.New("The text contains control characters.")
	}
	if strings.HasPrefix(trimmed, "!") {
		return errors.New("The ! prefix runs a shell command without a permission dialog, so it is not allowed.")
	}
	word := strings.ToLower(strings.Fields(trimmed)[0])
	if strings.HasPrefix(word, "/") {
		for _, c := range blockedCommands {
			// Prefixes are rejected too, because Enter can complete them to the full command.
			if strings.HasPrefix(c, word) {
				return fmt.Errorf("%s changes permissions or the account, so only the user may run it.", c)
			}
		}
	}
	return nil
}

func checkKey(s Status, key string) error {
	if err := needsHuman(s); err != nil {
		return err
	}
	if s == Working && key != "Escape" && key != "Ctrl+C" {
		return errors.New("While the session is working only Escape and Ctrl+C are allowed, because a permission dialog can appear at any time.")
	}
	return nil
}
