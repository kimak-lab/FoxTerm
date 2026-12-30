package ui

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/editorgate"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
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

// AllowAgain lets a computer of the user that was removed get in by itself again.
func (s *RemoteAccessService) AllowAgain(id string) error { return s.host.AllowAgain(id) }

// SetAgents changes which projects agents on a device may use here, and whether the user is asked before
// their prompts are sent. closeSessions also closes the
// sessions that they lose access to.
func (s *RemoteAccessService) SetAgents(id string, agents access.Agents, closeSessions bool) error {
	return s.host.SetAgents(id, agents, closeSessions)
}

// TurnOffPort closes a port of this computer that a device has on, and its connections. The user of
// the device may turn it on again.
func (s *RemoteAccessService) TurnOffPort(deviceID, projectID string, port int) error {
	return s.host.TurnOffPort(deviceID, projectID, port)
}

// SetEditors lets the editors on a device open projects of this computer, or not. It is as much as a shell here.
func (s *RemoteAccessService) SetEditors(deviceID string, on bool) error {
	return s.host.SetEditors(deviceID, on)
}

// StopEditors ends the connections of all editors on a device. Its user can open a project again.
func (s *RemoteAccessService) StopEditors(deviceID string) error { return s.host.StopEditors(deviceID) }

// ReplaceKey removes all devices and gives this computer another key.
func (s *RemoteAccessService) ReplaceKey() error { return s.host.ReplaceKey() }

// Log returns what happened lately, the newest first.
func (s *RemoteAccessService) Log() ([]access.Event, error) { return s.host.Log(recentEvents) }

// The methods for the screen are only for the UI too: an agent could otherwise show it to others.

// ScreenStatus tells whether this computer can share its screen, and what is missing otherwise.
func (s *RemoteAccessService) ScreenStatus(ctx context.Context) screen.Status {
	return s.host.ScreenStatus(ctx)
}

// Screen returns what is shared now, or nil.
func (s *RemoteAccessService) Screen() *host.ScreenSharing { return s.host.Screen() }

// SetUpScreen asks the user in a dialog of the system for the screen that devices can open. It tells
// whether they can use the mouse and keyboard there too.
func (s *RemoteAccessService) SetUpScreen(ctx context.Context) (bool, error) {
	return s.host.SetUpScreen(ctx)
}

// ShareScreen asks the user in a dialog of the system for a screen or a window, and shares it until
// StopScreen.
func (s *RemoteAccessService) ShareScreen(ctx context.Context, kind screen.Kind) error {
	return s.host.ShareScreen(ctx, kind)
}

// StopScreen ends sharing for everyone. Nobody can open the screen again until AllowScreen.
func (s *RemoteAccessService) StopScreen() error { return s.host.StopScreen() }

func (s *RemoteAccessService) AllowScreen() error { return s.host.AllowScreen() }

// SetScreenClipboard lets whoever has control of the screen copy and paste between the two computers.
func (s *RemoteAccessService) SetScreenClipboard(on bool) error {
	return s.host.SetScreenClipboard(on)
}

// TakeBackScreen takes control of the screen from the device that has it.
func (s *RemoteAccessService) TakeBackScreen() { s.host.TakeBackScreen() }

func remoteDefaults(s settings.Settings) api.Defaults {
	return api.Defaults{Kind: s.Kind, Claude: api.Preset(s.Claude), Codex: api.Preset(s.Codex)}
}

// RemoteComputersService is the API for the computers that this one connects to. SessionService has
// their projects and terminals.
type RemoteComputersService struct {
	computers *client.Computers
	screens   *screenWindows
	gate      *editorgate.Gate
}

// syncEditors tells the gate, and through it ssh, for which computers editors are on.
func (s *RemoteComputersService) syncEditors() error {
	on, err := s.computers.WithEditors()
	if err != nil {
		return err
	}
	return s.gate.SetComputers(on)
}

// SetEditors lets editors on this computer open projects of another one, or not. FoxTerm adds a line to the settings
// of ssh of the user for that, so the user must have agreed.
func (s *RemoteComputersService) SetEditors(id string, on bool) error {
	if err := s.computers.SetEditors(id, on); err != nil {
		return err
	}
	if err := s.syncEditors(); err != nil {
		if on {
			_ = s.computers.SetEditors(id, false)
		}
		return fmt.Errorf("The settings of ssh could not be changed: %w", err)
	}
	return nil
}

// Editors returns the editors that are connected to other computers, and the ones that the user is asked about.
func (s *RemoteComputersService) Editors() editorgate.State { return s.gate.State() }

// AnswerEditor lets an editor connect that the user is asked about, or not.
func (s *RemoteComputersService) AnswerEditor(id int, ok bool) { s.gate.Decide(id, ok) }

// StopEditors ends the connections of all editors to another computer.
func (s *RemoteComputersService) StopEditors(id string) { s.gate.Stop(id) }

// OpenScreen opens the window that shows the screen of another computer.
func (s *RemoteComputersService) OpenScreen(id string) error { return s.screens.open(id) }

func (s *RemoteComputersService) List() []client.State { return s.computers.List() }

// AddResult is what has become of an attempt to add a computer.
type AddResult struct {
	ID string `json:"id"`
	// Message says why it failed.
	Message string `json:"message"`
}

// OwnComputers returns the other computers of the user that can be added without an address.
func (s *RemoteComputersService) OwnComputers() []client.OwnComputer {
	return s.computers.OwnComputers()
}

// AddOwn adds one of them. It needs nothing from the user on the other one.
func (s *RemoteComputersService) AddOwn(ctx context.Context, account, org, device string) AddResult {
	id, err := s.computers.AddOwn(ctx, account, org, device)
	if err != nil {
		return AddResult{Message: err.Error()}
	}
	return AddResult{ID: id}
}

// Add waits until the user has approved this computer on the other one. Meanwhile, the event
// "pairing-code" has the code that both show.
func (s *RemoteComputersService) Add(ctx context.Context, name, address string) AddResult {
	id, err := s.computers.Add(ctx, name, address, func(code string) {
		if ctx.Err() == nil {
			application.Get().Event.Emit("pairing-code", code)
		}
	})
	if err != nil {
		return AddResult{Message: err.Error()}
	}
	// A computer that is added again starts without editors.
	if err := s.syncEditors(); err != nil {
		log.Printf("cannot change the settings of ssh: %v", err)
	}
	return AddResult{ID: id}
}

// Connect tries again right away.
func (s *RemoteComputersService) Connect(id string) error {
	c, err := s.computers.Get(id)
	if err == nil {
		c.Retry()
	}
	return err
}

// Remove forgets a computer. Its terminals keep running there.
func (s *RemoteComputersService) Remove(id string) error {
	err := s.computers.Remove(id)
	return errors.Join(err, s.syncEditors())
}

// Models asks an AI CLI on another computer which models the user can choose there.
func (s *RemoteComputersService) Models(ctx context.Context, id string, kind session.Kind) ([]session.Model, error) {
	c, err := s.computers.Get(id)
	if err != nil {
		return nil, err
	}
	return c.Models(ctx, kind)
}

// Defaults returns what a new terminal on another computer starts with.
func (s *RemoteComputersService) Defaults(id string) (api.Defaults, error) {
	c, err := s.computers.Get(id)
	if err != nil {
		return api.Defaults{}, err
	}
	return c.Defaults()
}

// Ports returns the ports that the user has added to a project of another computer. List says which
// of them are on. The methods for ports are only for the UI: agents must not reach them.
func (s *RemoteComputersService) Ports(projectID string) ([]client.Port, error) {
	return s.computers.Ports(projectID)
}

// AddPort adds a port to a project of another computer, without turning it on.
func (s *RemoteComputersService) AddPort(projectID string, port client.Port) error {
	return s.computers.AddPort(projectID, port)
}

// ChangePort changes which number a port has on this computer.
func (s *RemoteComputersService) ChangePort(projectID string, port client.Port) error {
	return s.computers.ChangePort(projectID, port)
}

// RemovePort turns a port off and takes it out of the list.
func (s *RemoteComputersService) RemovePort(projectID string, remote int) error {
	return s.computers.RemovePort(projectID, remote)
}

// TurnOnPort opens a port of another computer on this one. It returns before the port is open.
func (s *RemoteComputersService) TurnOnPort(projectID string, remote int) error {
	return s.computers.TurnOnPort(projectID, remote)
}

// TurnOffPort frees the number of a port on this computer.
func (s *RemoteComputersService) TurnOffPort(projectID string, remote int) error {
	return s.computers.TurnOffPort(projectID, remote)
}

// ListFolder returns the folders in a folder on another computer, because its own folder picker would
// open on the screen there. Without a path, it starts at the home folder.
func (s *RemoteComputersService) ListFolder(id, path, child string) (api.Folder, error) {
	c, err := s.computers.Get(id)
	if err != nil {
		return api.Folder{}, err
	}
	return c.ListFolder(path, child)
}
