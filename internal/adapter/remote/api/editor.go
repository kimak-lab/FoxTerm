package api

import (
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/editor"
)

// An editor on the client can have a project of the host open. It then has a connection of its own, on which only the
// operations here are allowed. It is as much as a shell on the host, so the owner must have allowed it for the device,
// and no agent gets it.
const (
	// FeatureEditors means that the host knows these operations.
	FeatureEditors = "editors"
	// FeatureEditorOnly is like FeaturePortsOnly, for one connection of an editor.
	FeatureEditorOnly = "editor-only"

	// EditorCheck asks on the usual connection whether the device may do this.
	EditorCheck = "editor-check"
	// EditorOn takes EditorOnArgs, and comes first on a connection for an editor.
	EditorOn = "editor-on"
	// EditorOpen takes EditorOpenArgs, and opens a stream.
	EditorOpen = "editor-open"
	// EditorWindow and EditorClose are like PortWindow and PortClose.
	EditorWindow = "editor-window"
	EditorClose  = "editor-close"
	// EditorStopped is the event that the user of the host has stopped the editors of the device.
	EditorStopped = "editor-stopped"
)

const (
	// EditorsOff means that the owner has not allowed editors for this device.
	EditorsOff Code = "editors-off"
	// EditorTurnedOff is like PortTurnedOff: the user of the host has stopped the editors, and the user of the client
	// has not opened one since.
	EditorTurnedOff Code = "editor-turned-off"
)

// EditorHello is what a client starts a connection for an editor with.
func EditorHello(app string) wire.Hello {
	h := Hello(app)
	h.Features = append(h.Features, FeatureEditorOnly)
	return h
}

type EditorOnArgs struct {
	Editor editor.ID `json:"editor"`
	// Again means that the editor connects again by itself, and its user has not just asked for it.
	Again bool `json:"again,omitempty"`
}

// EditorUse is what a stream is for.
type EditorUse string

const (
	// EditorRun runs Command in a shell, or a shell. The stream has the parts of package wire.
	EditorRun EditorUse = "run"
	// EditorDial connects to Port on the loopback of the host.
	EditorDial EditorUse = "dial"
	// EditorFiles is SFTP.
	EditorFiles EditorUse = "files"
)

type EditorOpenArgs struct {
	Stream   uint32          `json:"stream"`
	Use      EditorUse       `json:"use"`
	Command  string          `json:"command,omitempty"`
	Terminal editor.Terminal `json:"terminal,omitzero"`
	Port     int             `json:"port,omitempty"`
}
