package main

import (
	"foxterm/internal/remote/access"
	"foxterm/internal/remote/api"
	"foxterm/internal/remote/host"
	"foxterm/internal/settings"
)

// recentEvents is how much of the log the settings show.
const recentEvents = 200

// RemoteAccessService is the API for the computers that may connect to this one. Only the UI has it:
// over MCP, an agent could let itself in and answer its own permission dialogs.
type RemoteAccessService struct{ host *host.Switch }

func (s *RemoteAccessService) State() (host.SwitchState, error) { return s.host.State() }

// AddDevice lets one device ask for approval in the next minutes.
func (s *RemoteAccessService) AddDevice() error { return s.host.AddDevice() }

func (s *RemoteAccessService) CancelAddDevice() { s.host.CancelAddDevice() }

// Approve adds the device that asks, once the user has compared the codes.
func (s *RemoteAccessService) Approve(requestID, name string) error {
	return s.host.Approve(requestID, name)
}

func (s *RemoteAccessService) Refuse(requestID string) error { return s.host.Refuse(requestID) }

// RemoveDevice takes all rights from a device and disconnects it.
func (s *RemoteAccessService) RemoveDevice(id string) error { return s.host.RemoveDevice(id) }

// ReplaceKey removes all devices and gives this computer another key.
func (s *RemoteAccessService) ReplaceKey() error { return s.host.ReplaceKey() }

// Log returns what happened lately, the newest first.
func (s *RemoteAccessService) Log() ([]access.Event, error) { return s.host.Log(recentEvents) }

func remoteDefaults(s settings.Settings) api.Defaults {
	return api.Defaults{Kind: s.Kind, Claude: api.Preset(s.Claude), Codex: api.Preset(s.Codex)}
}
