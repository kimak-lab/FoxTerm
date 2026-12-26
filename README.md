<div align="center">

<img src="build/logo.svg" width="112" alt="" />

# FoxTerm

**Control your AI CLIs from one window: Claude Code and Codex sessions, side by side and grouped by project.**

[![Build](https://github.com/kimak-lab/FoxTerm/actions/workflows/build.yml/badge.svg?branch=main)](https://github.com/kimak-lab/FoxTerm/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/kimak-lab/FoxTerm)](https://github.com/kimak-lab/FoxTerm/releases/latest)
[![License](https://img.shields.io/github/license/kimak-lab/FoxTerm)](LICENSE)

[Installation](#installation) · [Usage](#usage) · [MCP tools](#mcp-tools) · [Limitations](#limitations) · [Contributing](CONTRIBUTING.md)

</div>

FoxTerm is a desktop app for Linux and Windows for running interactive Claude Code and Codex sessions and shells. It is also an MCP server that lets other agents control its AI sessions, while you watch and answer their permission dialogs yourself.

- **Projects**: one folder is one project, with as many terminals as you need, side by side in a grid that you can rearrange.
- **Sessions that continue**: projects and terminals are saved, and Claude Code and Codex pick up their last conversation.
- **Status at a glance**: the window title tells you how many sessions are waiting for you.
- **Control over MCP**: an agent can start a session, send a prompt, wait for the answer, and read the screen.
- **You keep the approvals**: permission and folder trust dialogs can only be answered in the app window.
- **Your other computers**: use the terminals of one computer from another one, over ssh, and let your agents open sessions there. Both are off until you turn them on.
- **Signed updates**: every release is signed, and the app checks the signature before it updates itself.

Built with [Go](https://go.dev), [Wails v3](https://wails.io), [SvelteKit](https://svelte.dev), and [xterm.js](https://xtermjs.org).

## Installation

You need `claude`, `codex`, or both, and one of these systems, on amd64 or arm64:

| System | Requirements |
|---|---|
| Linux | GTK 4, WebKitGTK 6.0, and OpenSSL 3 for the installer |
| Windows | Windows 10 version 1809 or newer, the [WebView2 runtime](https://developer.microsoft.com/microsoft-edge/webview2/) (part of Windows 11), and the optional feature OpenSSH Client for the installer |

On Linux:

```bash
curl -fsSL https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.sh | bash
```

On Windows, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.ps1 | iex
```

The scripts, [`install.sh`](install.sh) and [`install.ps1`](install.ps1), install the latest release for the current user, after checking its signature. Nothing is installed if the check fails. Run the same command again to update.

| System | Location | Opened from |
|---|---|---|
| Linux | `~/.local/bin/foxterm` | The application menu |
| Windows | `%LOCALAPPDATA%\Programs\FoxTerm\foxterm.exe` | The Start menu |

To choose a version or another folder, set `VERSION` and `INSTALL_DIR`:

```bash
curl -fsSL https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.sh | VERSION=v1.2.3 INSTALL_DIR=~/bin bash
```

```powershell
$env:VERSION = 'v1.2.3'; $env:INSTALL_DIR = 'D:\FoxTerm'; irm https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.ps1 | iex
```

Choose a folder you can write to, so that the app can update itself.

You can also download the files from the [latest release](https://github.com/kimak-lab/FoxTerm/releases/latest). The Windows app is not signed with a certificate from Microsoft, so Windows warns about files that you download with a browser. [Verify the download](#verify-a-download) before you allow it to run.

### Connect your agents

This step is optional: it lets an agent open and control sessions in the app. For Claude Code:

```bash
claude mcp add -s user foxterm -- ~/.local/bin/foxterm mcp
```

For Codex:

```bash
codex mcp add foxterm -- ~/.local/bin/foxterm mcp
```

These are the commands for Linux. On Windows, use the full path of `foxterm.exe`. The installer prints the command for Claude Code with the right path.

### From source

Install the [development requirements](CONTRIBUTING.md#requirements), then:

```bash
git clone https://github.com/kimak-lab/FoxTerm.git
cd FoxTerm
wails3 task build
./bin/foxterm
```

On Windows, the program is `bin\foxterm.exe`.

## Usage

Open FoxTerm from the menu of your system, run `foxterm`, or let the `start` or `create_project` tool open it.

- A project is one folder, no matter how many repos are inside it. Each project can hold many terminals: Claude Code, Codex, or shells.
- Projects and terminals are saved when the app quits. A saved terminal only starts when you click it: Claude Code and Codex continue their last conversation, a shell starts fresh in the same folder.
- All terminals of a project are shown together in a two-column grid. Drag a terminal by its title to move it: to the left or right side of another terminal to place them side by side, or to its top or bottom edge for a row of its own. Drag the dividers to resize, and double-click a title to maximize. The layout is saved too.
- Right-click a project in the sidebar, or press Shift+F10 on it, to rename it, change or open its folder, copy its path, open all its saved terminals, or remove it.
- Drag the right edge of the sidebar to resize it, or double-click the edge to reset it. The width is remembered.
- Drag a project in the sidebar to change the order, or press Alt+↑ or Alt+↓ on it. Pinned projects always come first: pin one from its right-click menu, or drag it between projects that are pinned already. The `list_projects` tool uses the same order.
- Changing the folder of a project moves no files. If you have already moved the folder yourself, its terminals are reopened in the new one, with their conversations. Claude Code needs version 2.1.223 or newer for that; an older version starts a new conversation. While the old folder still exists, terminals stay in it.
- Removing a project closes its terminals without touching its folder.
- Closing the window while terminals are still running, or while remote access is on, only hides it. Run the app again or use the tray icon to bring it back.
- "Stop all terminals and quit" in the tray menu stops all processes.
- In a terminal: `Ctrl+Shift+C` copies and `Ctrl+Shift+V` pastes, and `Shift+Enter` inserts a new line in Claude Code and Codex. `Ctrl+Enter` in Claude Code sends the messages you have queued right away, which needs version 2.1.275 or newer.

### Settings

Open **Settings** at the bottom of the sidebar. Changes are saved and applied right away.

- **General**: a dark or light theme, or the one of your desktop. Also the version, a check for updates, and whether the app checks by itself.
- **Terminal**: the font, chosen from the monospace fonts installed on the computer (on Linux, this needs `fc-list`), its size, and the number of scrollback lines. Also the type that the New terminal dialog starts with, and the path of the shell.
- **Notifications**: desktop notifications when a Claude Code or Codex session, on this computer or on another one that you use from it, needs permission, asks a question, wants to send, has finished, or has failed, while you are not looking at it. You can turn off each kind or all of them, choose which sessions of each other computer count, mute a project from its menu in the sidebar, and add the command or answer, or a sound. A click shows the terminal and answers nothing. If your own hooks notify you too, [the guide](docs/notifications.md#two-notifications-for-one-thing) shows how to get only one notification.
- **AI CLIs**: for Claude Code and Codex, the model and permission mode that the New terminal dialog starts with, and the path of the program. The models are the ones that Claude Code and Codex offer for your account; asking for them uses no quota. Sessions opened over MCP use them too, unless the agent names its own model or permission mode. This includes `auto` and `default`.

  The permission mode `default` passes no permission flag, so the configuration of Claude Code or Codex decides. That can allow everything without asking, for example with `bypassPermissions` in Claude Code, or `approval_policy = "never"` with `sandbox_mode = "danger-full-access"` in Codex. When a session is reopened, Claude Code restores the mode it was in, with [some exceptions](https://code.claude.com/docs/en/sessions), and Codex applies its own rules.
- **MCP**: whether you confirm before an agent submits a prompt or command. This is on by default. Permission dialogs stay yours to answer either way. This is not for agents on your other computers, which have a setting of their own under **Remote access**.
- **Remote access**: whether your other computers may connect, which ones, which projects their agents may use, whether you confirm the prompts of these agents, and a log. See below. This is off by default.

Program paths apply to terminals opened from then on. They take precedence over `CLAUDE_BIN`, `CODEX_BIN`, and `SHELL`. Windows does not use `SHELL`: the default there is PowerShell 7, or else Windows PowerShell.

Settings cannot be read or changed over MCP.

### Remote access

FoxTerm can show the projects and terminals of another computer of yours, over ssh. Turn on **Settings > Remote access** on that computer, then choose **Add computer** in the sidebar of this one. Both must be in the same local network or VPN. [The guide](docs/remote-access.md) explains how to set it up, and what it does and does not protect.

You can also [open a port of that computer](docs/remote-access.md#open-a-port-of-the-host), such as a dev server, on `localhost` of this one. It is only open while you turn it on.

A computer that you approve can answer permission dialogs and open shells. Its AI agents can do nothing until you allow it, for all projects or for the ones you choose. [They can then open sessions there](docs/remote-access.md#let-agents-use-another-computer), but every permission dialog waits for you, and so does every prompt, unless you turn that off for the computer. Only Linux has been tested. Agents on another computer have only automatic tests so far, and ports have also only been checked on one computer that played both parts.

### Codex

The first time you open Codex, it shows "Hooks need review" for the three hooks of this app. Check that the commands point to `foxterm`, then trust them. Codex remembers this, and asks again only if the app moves to another folder. Without the hooks the status still works, but the last answer is not available and the conversation cannot be continued later.

| Permission mode | Codex runs with |
|---|---|
| `default` | What your Codex configuration says. Can only be chosen in the app window, for a terminal or in the settings |
| `manual` | A read-only sandbox. Asks before going beyond it |
| `acceptEdits` | A sandbox that can write in the working folder. Asks before going beyond it |
| `auto` | Requests reviewed by Codex itself. Can only be chosen in the app window, for a terminal or in the settings |

Unlike Claude Code, Codex runs commands inside its sandbox without asking in the other modes. They replace the approval and sandbox settings in your Codex configuration.

## MCP tools

| Tool | Purpose |
|---|---|
| `create_project` | Adds the existing folder `path` as an empty project, with an optional `name`. The agent asks you for the path if you have not given it |
| `list_projects` | Lists the projects and their folders, including projects without sessions |
| `update_project` | Changes the name of a project with `new_name`, its folder with `path`, or both. Sessions keep running in the working folder they have, but their full names follow the new project name |
| `delete_project` | Removes a project that has no terminals, without touching its folder |
| `start` | Opens a session in `cwd`, with an `agent` (`claude` or `codex`), a `model`, and a `permission_mode` (`manual`, `acceptEdits`, or, for Claude only, `plan`). An omitted `model` or `permission_mode` comes from the settings |
| `resume` | Reopens a `saved` or `ended` session and continues its conversation |
| `rename` | Gives a session a `new_name` within its project. It keeps running and keeps its place on screen |
| `input_prompt` | Types a prompt or slash command without submitting it; only while `idle` |
| `send` | Asks you to confirm in the app window, unless you turned that off in the settings, then presses Enter; only while `idle` |
| `key` | Presses keys, such as `Up`, `Down`, `Escape`, or `Shift+Tab` to switch the permission mode |
| `wait` | Waits until the session finishes or needs something, then returns the last answer |
| `screen` | Reads the screen and scrollback |
| `list`, `stop` | List and close sessions |

Sessions are referred to by their full name, `project/terminal`, for example `online-shop/api`. `start` only takes the terminal name: the session joins the closest project that contains `cwd`, or a new project if there is none. Use `create_project` to choose the project name yourself, or to make a subfolder of a project its own project.

### Tools for other computers

An agent gets these if you have added another computer under [Remote access](#remote-access). They only work in projects that you allow on that computer.

| Tool | Purpose |
|---|---|
| `remote_list` | Lists your other computers, the projects that agents may use there, and the sessions that agents opened from here |
| `remote_start` | Opens a session called `name` in a `project` on a `computer`, with an `agent`, a `model`, and a `permission_mode` as for `start`. If `auto` or `default` is chosen in the settings there, the session gets `manual` |
| `remote_prompt` | Writes a prompt or slash command without typing it into the terminal. More text is added on a new line, or replaces the first with `replace` |
| `remote_send` | Shows you all of that text in the app window, on either computer. If you choose **Send**, it is typed and submitted. If not, it is discarded. If you [turned that off](docs/remote-access.md#send-prompts-without-asking) on that computer, it is sent right away, unless there may be other text in the terminal |
| `remote_wait` | Waits until the session finishes or needs something, then returns the last answer |
| `remote_read` | Reads the screen, up to 200 lines of scrollback, and the text that was not sent yet |
| `remote_stop` | Closes a session that agents opened from here |

These sessions are called `computer:project/terminal`, for example `desktop:online-shop/api`. The name of the computer is the one in your sidebar, in lowercase letters, digits, and hyphens.

### Status

The status is not derived from the screen text. For Claude Code it comes from hooks installed per session through `--settings`, and the terminal title tells when a dialog was answered. For Codex it comes from the terminal title, which is set to show only the run state, and hooks supply the rest. The statuses are `starting`, `idle`, `working`, `question`, `permission`, `confirm`, `ended`, plus `saved` for sessions that have not been reopened yet. Your own hooks and settings still apply.

## Limitations

- Permission, plan approval, and folder trust dialogs can only be answered in the app window. All MCP input is rejected while such a dialog is open.
- Nothing that an agent types is submitted until you choose **Send** above the terminal, or press Enter in it yourself. If you choose **Don't send**, the text stays typed. You can turn this off in the settings. Agents then cannot open the list of slash commands by typing only `/`, because nobody would check which command they choose. The `key` tool can press Enter only in a multiple-choice question of Claude Code.
- Claude Code tells only through its terminal title that a permission was granted. If the title is turned off, or a new version changes it, the status stays `permission` until the tool finishes running. Tested with Claude Code 2.1.358.
- Codex questions are shown as `permission` too, so only the user can answer them.
- For Codex, the notification that a turn has finished needs its `Stop` hook, so approve the hooks with `/hooks`. The terminal title does not tell a finished turn from one that you interrupted, so an interrupted turn may be reported as finished too.
- Desktop notifications about another computer only come while it is connected, and with an earlier version of FoxTerm there, not for turns that have finished or failed. Windows cannot take one away, so old ones stay in its notification center. So far, only automatic tests on Linux have checked notifications: nobody has tried them on a real desktop, and nothing has been tested on Windows. [More in the guide](docs/notifications.md).
- The Codex status depends on the format of its terminal title. If a new version changes it, sessions stay `starting` and MCP input is rejected. Tested with Codex 0.180.0.
- The `auto` permission mode, which leaves approvals to the CLI's own classifier, cannot be requested with `start`, and neither can `default`. A `start` without `permission_mode` does use them if you chose one in the settings. An agent can also switch a session to it with `Shift+Tab`, without asking you. An `auto` session can be used and resumed over MCP.
- A mode chosen with `Shift+Tab` is not saved: a session that is reopened starts in the mode it was created with. A Claude Code session created with `default` is different, because Claude Code then restores its mode itself.
- Shells are not visible over MCP, because typing in a shell would bypass permission dialogs.
- On another computer, an agent only reaches the sessions that agents opened from the computer it runs on, in projects that you allow there. It cannot press keys, reopen or rename sessions, or change projects there.
- What a session shows can contain instructions that are meant to mislead the agent that reads it, for example from a file or a web page. Results from another computer are marked as data, but that does not stop this reliably.
- A project that still has terminals, including shells, cannot be removed over MCP. Remove it in the app window, or close its terminals first.
- The `!` prefix and commands such as `/permissions` or `/config` are rejected over MCP because they can bypass or change permissions. For Codex, only a short list of slash commands is allowed.
- These guards prevent accidents and are not a security boundary. Other processes of the same user can still find another way.
- Inside a session, this MCP server offers no tools, so that sessions cannot spawn sessions endlessly.

## Files and environment variables

| System | Socket and log | Project list and settings |
|---|---|---|
| Linux | `$XDG_RUNTIME_DIR/foxterm/`, or `/run/user/<uid>/foxterm/` if the variable is not set | `~/.config/foxterm/` |
| Windows | `%LOCALAPPDATA%\foxterm\` | `%APPDATA%\foxterm\` |

The project list is `projects.json`, and the settings are `settings.json`. If you use remote access, the folder `remote` has its keys, lists, and log.

| Variable | Purpose |
|---|---|
| `CLAUDE_BIN`, `CODEX_BIN` | Path to a different `claude` or `codex`, unless the settings name one |
| `FOXTERM_SOCKET` | Name of the folder for the socket, project list, and settings, for running a separate instance |

Every terminal gets `~/.local/bin` at the front of its `PATH` if it is not in there yet, so that hooks and tools installed there are found when the app is started from the desktop. On Windows, this is `%USERPROFILE%\.local\bin`.

## Updates

A release checks GitHub for a newer version when it opens and every 6 hours, unless you turn this off in the settings. You can also check from there. If there is one, a button appears in the sidebar. Nothing is downloaded until you click it and confirm. The app then restarts, which stops all running terminals.

An update is only installed if `SHA256SUMS` is signed with the release key built into the app and the archive matches it. Builds from source never check for updates.

MCP servers that are already running keep using the old version until the agent reconnects to them.

### Verify a download

On Linux, put `SHA256SUMS`, `SHA256SUMS.sig`, and [`release.pub`](build/release.pub) next to the downloaded file, then run:

```bash
openssl pkeyutl -verify -rawin -pubin -inkey release.pub -in SHA256SUMS -sigfile SHA256SUMS.sig
sha256sum -c --ignore-missing SHA256SUMS
```

Windows has no suitable OpenSSL, so `SHA256SUMS.sshsig` is a signature by the same key for `ssh-keygen`. Put it next to the downloaded file with `SHA256SUMS`. In the Command Prompt, run these commands, and compare the last output with the line of the file in `SHA256SUMS`:

```bat
echo foxterm ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJOQl04XJBzrnkpMWs7mfV3r4HmTl+NIgRU2JIiy4diE> signers
ssh-keygen -Y verify -f signers -I foxterm -n foxterm -s SHA256SUMS.sshsig < SHA256SUMS
certutil -hashfile foxterm-v1.2.3-windows-amd64.tar.gz SHA256
```

## Contributing

Bug reports, ideas, and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to build, test, and change the app.

Please report security problems privately, as described in [SECURITY.md](SECURITY.md).

## License

FoxTerm is licensed under the [Apache License 2.0](LICENSE). It includes third-party software under other licenses, listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

FoxTerm is an independent project. It is not affiliated with or endorsed by Anthropic or OpenAI. Claude and Codex belong to their respective owners.
