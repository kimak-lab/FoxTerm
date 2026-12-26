// Package lsp gives the file viewer the definitions, hover texts, and errors of a language server.
//
// A language server can run code of the project that it reads. So none runs for a project until the
// user has turned support on for it, in the app window, for the programs that FoxTerm showed (see
// grants.go). Agents, hooks, and other computers must not use this package.
//
// Go alone speaks the protocol: it builds every setting, sends only the few messages that reading
// needs, never workspace/executeCommand, and takes from the answers only places, plain text, and
// errors. A server is never taken from inside a project, and never downloaded.
//
// Lines and columns are counted from 1, and columns in UTF-16 code units, as in the viewer.
//
// Nothing here is logged.
package lsp

import "errors"

var (
	errClosed  = errors.New("FoxTerm is closing.")
	errStopped = errors.New("The language server has stopped.")
)
