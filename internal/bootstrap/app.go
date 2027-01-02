package bootstrap

import (
	"context"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"

	"github.com/wailsapp/wails/v3/pkg/updater"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/ui"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/botcli"
	"foxterm/internal/infra/botfiles"
	"foxterm/internal/infra/browser"
	localchecks "foxterm/internal/infra/checks"
	"foxterm/internal/infra/clipfiles"
	"foxterm/internal/infra/editor"
	"foxterm/internal/infra/editorhost"
	"foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/lsp"
	"foxterm/internal/infra/procenv"
	localscreen "foxterm/internal/infra/screen"
	"foxterm/internal/infra/settings"
	"foxterm/internal/infra/socket"
	"foxterm/internal/infra/storage"
	"foxterm/internal/infra/update"
	"foxterm/internal/infra/worktree"
	"foxterm/internal/usecase/bots"
	"foxterm/internal/usecase/checks"
	"foxterm/internal/usecase/sessions"
	"foxterm/internal/usecase/worktrees"
)

const repository = "kimak-lab/FoxTerm"

// runApp opens the app, or the window of the one that runs already.
func runApp(build Build) error {
	// During an update this process may be the helper that replaces the binary. It must get
	// here before the single-instance lock, which the old version still holds.
	updater.HandleHelperMode()

	address, err := socket.Path()
	if err != nil {
		return err
	}
	listener, ok, err := socket.Listen(address)
	if err != nil {
		return err
	}
	if !ok {
		return control.NewClient(address).Show(context.Background())
	}
	defer listener.Close()
	inSession := procenv.InChild()
	local.SetupEnv()
	store, err := socket.StorePath()
	if err != nil {
		return err
	}
	data := filepath.Dir(store)
	window := ui.New(ui.Config{
		Version: build.Version, Updatable: build.Version != DevVersion, Icon: build.Icon, Assets: build.Assets,
		Settings: settings.System(filepath.Join(data, "settings.json")), WebviewFolder: filepath.Join(data, "webview"),
	})
	browsers := browser.NewFacade(data)
	// This also deletes what is left of deleted profiles. An error is shown in the settings.
	go browsers.Prepare()
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	// Captured before SetupVideo and Wails add variables of their own.
	env := os.Environ()
	local.SetupVideo()
	trees, err := openWorktrees(data, env)
	if err != nil {
		return err
	}
	// The manager can call it before there is one, which does nothing.
	var remote *host.Switch
	var sharing *team
	var checked *checks.Service
	var helpers *bots.Service
	manager, err := sessions.NewManager(sessions.Config{
		Options:  window.SessionOptions(),
		Ports:    local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: address, Env: env}),
		Store:    storage.At(store),
		Browser:  browsers.SessionBrowser,
		Worktree: trees.Lookup,
		OnMoved: func(projectID, from, to string) {
			trees.Moved(context.Background(), projectID, from, to)
		},
		OnProjectRemoved: func(projectID, _ string) {
			sharing.projectRemoved(projectID)
			checked.ProjectRemoved(projectID)
			helpers.ProjectRemoved(projectID)
		},
		// A policy of an organization where the project is shared can ask for it.
		MustConfirm: func(projectID string) bool { return sharing.mustConfirm(projectID) },
		Locked:      func() error { return sharing.refused() },
		OnChange: func() {
			window.SessionsChanged()
			checked.SessionsChanged()
			remote.Changed()
		},
		OnAnswer:  func(i session.Info, ok bool) { remote.Answered(i, ok) },
		OnControl: func(e session.ControlEvent) { remote.Controlled(e) },
	})
	if err != nil {
		return err
	}
	checked = checks.New(checks.Config{
		File: storage.At(filepath.Join(data, "checks.json")), Runner: localchecks.System{Env: env}, Folders: local.Folders{},
		Projects: manager.Projects, Locked: manager.Locked, OnChange: window.ChecksChanged,
	})
	botFolder := filepath.Join(data, "bots")
	clis := botcli.System{Env: env}
	helpers = bots.New(bots.Config{
		File: storage.At(filepath.Join(botFolder, "bots.json")), Chats: botfiles.Store(botFolder), Runner: clis, Installed: clis.Installed,
		Folders: local.Folders{}, Projects: manager.Projects, Options: window.SessionOptions, Locked: manager.Locked,
		OnChange: window.BotsChanged, OnChat: window.BotSays,
		Computer: computerName(),
		Work:     func(folder string) bot.Work { return trees.State(context.Background(), folder) },
		// Neither is asked before the servers have said something, or the user wants it.
		Call: func(ctx context.Context, account, method, path string, in, out any) error {
			return sharing.orgs.Call(ctx, account, method, path, in, out)
		},
		Home: func(projectID string) string {
			home, err := sharing.wikiOf(projectID)
			if err != nil {
				return ""
			}
			return home.Account
		},
	})
	// Agents cannot do everything that the user can, also if they are bots.
	isAgent := func(pid int) bool {
		_, isBot := helpers.AgentOf([]int{pid})
		return isBot || manager.HasAgent([]int{pid})
	}
	languages := lsp.NewManager(lsp.Config{
		Folder: filepath.Join(data, "language"), Env: env, Projects: manager.Projects, OnChange: window.LanguageChanged,
	})
	vault := hostkeys.Vault(remoteFolder(store))
	// Nothing of it runs before the user sets it up, or a device asks for the screen.
	var shared screen.System
	if runtime.GOOS == "linux" {
		shared = localscreen.New(string(vault))
	}
	// What was copied between two computers. It is large, so it is not with the other data, which may be saved.
	copied := clipfiles.New(filepath.Join(cacheFolder(data), "clipboard"))
	go copied.Clean()
	sharing = newTeam(vault, window, manager, helpers, isAgent, build.Version, inSession)
	remote = host.NewSwitch(host.SwitchConfig{
		Vault: vault, Listen: sharing.listen, Manager: manager, App: build.Version, Files: files.System{}, Addrs: local.Addrs,
		Defaults: window.RemoteDefaults, OnChange: sharing.remoteChanged, OnPresence: window.PeopleChanged,
		OnControl: window.ControlChanged, OnDraft: window.Draft, OnNews: window.News,
		Screen: shared, ClipFiles: copied, Editors: editorhost.System{Env: env}, Sharing: sharing.gate(),
	})
	sharing.remote = remote
	clipboard := ui.Clipboard()
	computers := client.NewComputers(client.ComputersConfig{
		Folder: vault, App: build.Version, Open: client.Dial,
		OnOutput: window.Output, OnChange: window.ComputersChanged, OnProjects: window.ProjectsOf,
		OnPresence: window.PeopleChanged, OnControl: window.ControlChanged, OnControlNews: window.News,
		OnDraft:   window.Draft,
		Clipboard: clipboard, ClipFiles: copied, Internet: sharing.internet(),
	})
	sharing.computers = computers
	gate, err := newGate(gateParts{
		exe: exe, folder: filepath.Join(string(vault), "ssh"), window: window, isAgent: isAgent, computers: computers, log: vault.Log(),
	})
	if err != nil {
		return err
	}
	err = window.Open(ui.Parts{
		Manager: manager, Host: remote, Computers: computers, Browsers: browsers, Languages: languages,
		Editors:       editor.System{Env: env},
		Gate:          gate,
		Organizations: sharing.orgs,
		Door:          sharing.door,
		Started:       sharing.guard,
		Guests:        sharing.guests,
		OrgComputers:  sharing.others,
		Wiki:          sharing.wiki,
		Boards:        sharing.boards,
		Clipboard:     clipboard,
		Relays:        sharing.relays,
		Terminals:     client.NewTerminals(manager, sessions.NewWindow(manager, window.Output), files.System{}, computers, sharing.others),
		Checks:        checked,
		Bots:          helpers,
		Worktrees:     worktrees.Sessions{Store: trees, Manager: manager},
		FindFiles:     files.Find, Watcher: &files.Watcher{},
		Releases: func() (ui.Releases, error) {
			return update.New(update.Config{Repository: repository, PublicKey: build.ReleaseKey})
		},
		Shutdown: func() {
			// First, so that the browsers of agents end the way that keeps their logins.
			browsers.Close()
			languages.Close()
			checked.Close()
			helpers.Close()
			gate.Close()
			// Before the computers, or it could connect to them again.
			sharing.close()
			computers.Close()
			remote.Close()
			manager.Shutdown()
		},
	})
	if err != nil {
		return err
	}
	sharing.letIn()
	// After that, or it would first tell the others that nothing is shared here.
	sharing.start()
	go func() {
		if err := control.Serve(listener, manager, helpers, client.NewAgents(computers), window, sharing.wiki, window.AgentTool, window.Show); !errors.Is(err, net.ErrClosed) {
			log.Print(err)
		}
	}()
	return window.Run()
}

// listenRemote opens the port for other computers, on all addresses. Which ones may connect is checked for each
// connection, because a VPN can come up later.
func listenRemote(port int, admit func(from, to netip.Addr) error, guests func() bool) (net.Listener, error) {
	return h3.Listen(h3.Options{Address: ":" + strconv.Itoa(port), Knock: access.AllowedAddr, Admit: admit, Guests: guests})
}

// cacheFolder is the folder for what can be deleted at any time.
func cacheFolder(data string) string {
	cache, err := os.UserCacheDir()
	if err != nil {
		return data
	}
	return filepath.Join(cache, filepath.Base(data))
}

// openWorktrees reads the worktrees that FoxTerm has made. Their list is next to the one of projects.
func openWorktrees(data string, env []string) (*worktree.Store, error) {
	folder := data
	if local := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && local != "" {
		// Not in the roaming profile, which a system can copy between computers.
		folder = filepath.Join(local, filepath.Base(data))
	}
	return worktree.Open(worktree.Config{
		Store: filepath.Join(data, "worktrees.json"), Folder: filepath.Join(folder, "worktrees"), Env: env,
	})
}

// remoteFolder has what remote access needs, next to the list of projects.
func remoteFolder(store string) string { return filepath.Join(filepath.Dir(store), "remote") }
