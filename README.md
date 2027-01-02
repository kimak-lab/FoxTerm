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

> [!IMPORTANT]
> **From version 0.15, FoxTerm needs an organization.** It stays locked until you are a member of one, on a [FoxTerm Server](server/docs/install.md) that you or your company runs. You can run a server on your own computer, only for yourself. [What this means, also before you update](docs/organizations.md#foxterm-needs-an-organization)

- **Projects**: one folder is one project, with as many terminals as you need, side by side in a grid that you can rearrange.
- **Sessions that continue**: projects and terminals are saved, and Claude Code and Codex pick up their last conversation.
- **Status at a glance**: the window title tells you how many sessions are waiting for you.
- **Bots**: helpers with a name and a role that they keep. You talk to them in a chat instead of a terminal, in any of your projects.
- **Control over MCP**: an agent can start a session, send a prompt, wait for the answer, and read the screen.
- **You keep the approvals**: permission and folder trust dialogs can only be answered in the app window.
- **Your other computers**: use the terminals of one computer from another one, without an ssh server, and let your agents open sessions there. Both are off until you turn them on.
- **A browser for your pages**: open the page of a project in Chrome or Brave, with logins that are kept apart from your own browser, or with a profile that you already have there.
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

> [!IMPORTANT]
> There are no new releases for Windows for now. The last one is v0.19.0, so the command for Windows names it. Until they are back, FoxTerm on Windows gets no updates, and no fixes either.

On Windows, in PowerShell:

```powershell
$env:VERSION = 'v0.19.0'; irm https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.ps1 | iex
```

When you open FoxTerm for the first time, it asks for the address of your server. If there is none yet, [install one](server/docs/install.md): on [this computer](server/docs/install.md#only-for-this-computer), or on another one that everybody can reach.

The scripts, [`install.sh`](install.sh) and [`install.ps1`](install.ps1), install a release for the current user, by default the latest, after checking its signature. Nothing is installed if the check fails. On Linux, run the same command again to update.

| System | Location | Opened from |
|---|---|---|
| Linux | `~/.local/bin/foxterm` | The application menu |
| Windows | `%LOCALAPPDATA%\Programs\FoxTerm\foxterm.exe` | The Start menu |

To choose a version or another folder, set `VERSION` and `INSTALL_DIR`:

```bash
curl -fsSL https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.sh | VERSION=v1.2.3 INSTALL_DIR=~/bin bash
```

```powershell
$env:VERSION = 'v0.19.0'; $env:INSTALL_DIR = 'D:\FoxTerm'; irm https://raw.githubusercontent.com/kimak-lab/FoxTerm/main/install.ps1 | iex
```

Choose a folder you can write to, so that the app can update itself.

You can also download the files from the [latest release](https://github.com/kimak-lab/FoxTerm/releases/latest), or for Windows from [v0.19.0](https://github.com/kimak-lab/FoxTerm/releases/tag/v0.19.0). The Windows app is not signed with a certificate from Microsoft, so Windows warns about files that you download with a browser. [Verify the download](#verify-a-download) before you allow it to run.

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
- Right-click a terminal in the sidebar, or press Shift+F10 on it, to open it again, maximize it, rename it, copy its last answer, its folder, or the command that continues its conversation outside of FoxTerm, or close it. Only terminals of this computer can be renamed.
- A name that you give a Claude Code terminal is also the name of its session in Claude Code: in its title, in `/resume`, and for other sessions that send it messages. If you rename the terminal, Claude Code gets the new name when you open the terminal again, in the place of one from `/rename`. Without a name of yours, Claude Code makes its own. Codex cannot be given a name.
- Drag the right edge of the sidebar to resize it, or double-click the edge to reset it. The width is remembered.
- Drag a project in the sidebar to change the order, or press Alt+↑ or Alt+↓ on it. Pinned projects always come first: pin one from its right-click menu, or drag it between projects that are pinned already. The `list_projects` tool uses the same order.
- Changing the folder of a project moves no files. If you have already moved the folder yourself, its terminals are reopened in the new one, with their conversations. Claude Code needs version 2.1.223 or newer for that; an older version starts a new conversation. While the old folder still exists, terminals stay in it.
- Removing a project closes its terminals without touching its folder.
- Closing the window while terminals are still running, while a bot works, or while remote access is on, only hides it. Run the app again or use the tray icon to bring it back.
- "Stop all terminals and quit" in the tray menu stops all processes.
- In a terminal: `Ctrl+Shift+C` copies and `Ctrl+Shift+V` pastes, and `Shift+Enter` inserts a new line in Claude Code and Codex. `Ctrl+Enter` in Claude Code sends the messages you have queued right away, which needs version 2.1.275 or newer.
- To attach files, drag them from the file manager onto a terminal. FoxTerm types their paths there without pressing Enter, and Claude Code and Codex turn the path of an image into an attachment. A terminal that waits for your answer takes no files, and neither does one on another computer, because the files are not there.

### Wiki

Each organization has a [wiki](docs/wiki.md): pages in Markdown that all of its members can read and change, on each of their computers. Open it at the top of the sidebar. The pages are on the server of the organization, and whoever runs it can read them.

### Boards

Each organization can have [boards](docs/board.md) for its work: issues in columns, with comments, screenshots, epics, and a backlog. All of its members can use them, on each of their computers. Open **Board** at the top of the sidebar. The boards are on the server of the organization, and whoever runs it can read them.

### Bots

A bot is a helper with a name and a role that it keeps, such as a reviewer. You talk to it in a chat, not in a terminal, and it can work in each of your projects on this computer. Open **Bots** at the top of the sidebar, and begin with an example or with a bot of your own.

- A bot runs on the Claude Code or Codex that is installed on this computer, with your own login, and uses your quota. FoxTerm does not read, keep, or pass on that login. You cannot change which of the two a bot runs on later.
- The role is added to the instructions of the AI CLI. If you change it, it counts from your next message, also in old chats.
- A chat works in one project, or in none. You choose that before the first message, and it stays. Without a project, the bot has an empty folder of its own. Start a new chat to work somewhere else.
- The first time that a bot should work in a project, FoxTerm asks whether you trust the folder, because its settings and hooks then apply and can run programs. The answer counts for all bots, until the project has another folder.
- **The permission decides what a bot may do, not its role.** With **Ask before changing anything**, a card above the message box shows the whole command or change, and nothing happens until you choose **Allow once**. The other choice lets a Claude Code bot edit files, and a Codex bot also run commands in the folder, without asking. What you always allow in your own settings of Claude Code or Codex is not asked for either.
- Only you can make, change, and use bots and answer their cards, in the app window. Agents cannot do that over MCP and do not see bots in `list`.
- A bot can control the terminals of FoxTerm: it gets the same MCP tools as an agent outside of FoxTerm, for all of your projects and [other computers](docs/remote-access.md), if the MCP server of FoxTerm is set up in its AI CLI. What you turn off in **Settings > MCP** is off for bots too, and **Confirm before sending** also applies to them. The sessions that a bot opens cannot open more. The wiki is the one of the project of the chat.
- **A bot and the agents in terminals talk by message.** The bot sends its work with `send_message`, and the agent answers to the chat in the same way. The bot does not watch the terminal: if an agent never answers, the bot does not notice. An answer wakes the bot, which then goes on by itself, as often as it takes. That uses your quota without a new message from you. **Stop** ends that: later answers stay in the chat until you let the bot read them, or write to it.
- **Allow once** on the card for a message also confirms sending it, so you are not asked again in the terminal, unless there may be other text in it.
- Up to 4 bots work at the same time, and the others wait for their turn. Bots stop when FoxTerm quits. A card that is still open then counts as denied, and the chat can continue later.
- Deleting a bot deletes its chats. The files that it has changed stay.

#### Bots on all your computers

If you are signed in to a [FoxTerm Server](docs/organizations.md), FoxTerm asks once on each computer whether to keep your bots there. You then see the same bots and chats on all your computers, and can go on with a chat on another one. You can change the answer in **Settings > Bots**.

- **Whoever runs the server can read your chats.** It gets the roles, your messages, the answers, the changes to files, and what commands return, which can have code and passwords in it. Nobody in your organizations sees them, not even an Owner.
- A chat is used on one computer at a time, and the others show it. Choose **Continue here** to go on with it, and the project in which it works there. If the bot still works on the other computer, wait for it or stop it there first.
- The bot is told that you write from another computer now, and gets what was said before, because the AI CLI on this computer does not know it. In a long chat, that is the newest part: the messages first, then what commands returned.
- **Your files do not move with the chat.** Use git for that. FoxTerm tells you, and the bot, if the other computer has changes that are not committed, or is at another commit.
- A bot has the same permission on all your computers. Whether you trust a folder is asked on each of them.
- Without the server, you can use the chats of this computer as before, and they are sent later. If you have gone on with a chat elsewhere before this computer had sent all of it, what was missing stays as a chat of its own, marked as a copy.
- A chat in a project of an organization on another server stays on this computer.
- Deleting a bot or a chat deletes it on the server and on all your computers. A backup of the server can still have it.

### Checks

An agent that says it is done may be wrong. A check is a command of yours that tells, such as the one that runs the tests. Choose **Check…** in the right-click menu of a project on this computer, and enter the command. Each Claude Code and Codex session of the project then has a button for it next to its status. It runs the command in the folder of the session, or in its worktree, and shows the output.

- The check has passed if the command exits with 0. A result becomes **Outdated** as soon as an agent works in that folder again. Changes that you make yourself are not noticed.
- Sessions in the same folder share the result. The sidebar shows in how many sessions of a project the check has failed.
- FoxTerm ends a command that takes longer than the time you set, by default 5 minutes, with everything that it has started. On Windows, this also ends what a finished command has left running.
- The command runs with all your rights, outside the sandbox of the agent, and so does the code that the agent has just written. An agent can also change the tests, so still look at what it did.
- Only you can set and run a check. Agents cannot do that over MCP, and they are not told the result. Sessions that an agent on another computer has opened have no check.
- It runs without a terminal, in your shell on Linux and macOS and in `cmd.exe` on Windows, so it cannot ask you anything. Results are gone when FoxTerm quits.

### Worktrees

To try something in a new session without touching the files you work on, choose **In a new worktree** in the New terminal dialog. FoxTerm makes a [git worktree](https://git-scm.com/docs/git-worktree) of the repository on a new branch, by default `foxterm/<terminal name>`, and opens the terminal there. If the project has several repositories, you choose one. This needs Git 2.31 or newer, and is for projects on this computer.

- Only committed files are in the new worktree. Uncommitted changes, new files, `.env`, `node_modules`, and the content of submodules are not copied, and nothing is installed. Git LFS files stay pointers until you run `git lfs pull` there.
- While FoxTerm runs Git, no hook and no filter of the repository runs, and no hook of yours either. Filters that you set up for yourself, such as Git LFS, still apply.
- A worktree only separates files. Ports, databases, and your login are shared, and the session runs with your account. It is not a sandbox.
- The worktree is in the data folder of FoxTerm, so Claude Code does not read a `CLAUDE.md` in a folder above the repository, and paths to neighboring folders do not work there. The files panel keeps showing the folder of the project.
- Closing a terminal keeps its worktree. To remove it, tick the box when you close the terminal, or choose **Worktrees…** in the menu of the project. FoxTerm first names the uncommitted, new, and ignored files, and the commits that would be lost, and asks again if something changed meanwhile. It refuses while a terminal runs in the worktree. It only removes worktrees that it made.
- The branch is kept unless you choose to delete it, which FoxTerm asks separately.

Agents cannot make or remove worktrees. A session that an agent starts in the folder of a worktree joins the project of the worktree.

### Settings

Open **Settings** at the bottom of the sidebar. Changes are saved and applied right away.

- **General**: a dark or light theme, or the one of your desktop. The language, English or Bahasa Indonesia, or the one of your system. Also the version, a check for updates, and whether the app checks by itself.
- **Terminal**: the font, chosen from the monospace fonts installed on the computer (on Linux, this needs `fc-list`), its size, and the number of scrollback lines. Also the type that the New terminal dialog starts with, and the path of the shell.
- **Notifications**: desktop notifications when a [bot](#bots), or a Claude Code or Codex session on this computer or on another one that you use from it, needs permission, asks a question, wants to send, has finished, or has failed, while you are not looking at it. You can turn off each kind or all of them, choose which sessions of each other computer count, mute a project from its menu in the sidebar, and add the command or answer, or a sound. A click shows the terminal and answers nothing. If your own hooks notify you too, [the guide](docs/notifications.md#two-notifications-for-one-thing) shows how to get only one notification.
- **AI CLIs**: for Claude Code and Codex, the model and permission mode that the New terminal dialog starts with, and the path of the program. The models are the ones that Claude Code and Codex offer for your account; asking for them uses no quota. Sessions opened over MCP use them too, unless the agent names its own model or permission mode. This includes `auto` and `default`.

  The permission mode `default` passes no permission flag, so the configuration of Claude Code or Codex decides. That can allow everything without asking, for example with `bypassPermissions` in Claude Code, or `approval_policy = "never"` with `sandbox_mode = "danger-full-access"` in Codex. When a session is reopened, Claude Code restores the mode it was in, with [some exceptions](https://code.claude.com/docs/en/sessions), and Codex applies its own rules.
- **MCP**: whether you confirm before an agent submits a prompt or command. This is on by default. Permission dialogs stay yours to answer either way. This is not for agents on your other computers, which have a setting of their own under **Remote access**. Below it are all [MCP tools](#mcp-tools), each with a switch. The app refuses a tool that is off at once, also from an agent that is connected already. The [tools for shells](#shells-for-agents) are off until you turn them on.
- **Remote access**: whether your other computers may connect, which ones, which projects their agents may use, whether you confirm the prompts of these agents, and a log. See below. This is off by default.
- **Organizations**: the servers that you are signed in to, your organizations with their members, and your devices. See [the guide](docs/organizations.md).
- **Browser**: the browser for [pages of your projects](#browser), and its profiles.

Program paths apply to terminals opened from then on. They take precedence over `CLAUDE_BIN`, `CODEX_BIN`, and `SHELL`. Windows does not use `SHELL`: the default there is PowerShell 7, or else Windows PowerShell.

Settings cannot be read or changed over MCP.

### Files panel

Choose **Files** at the top of a project to read its files beside its terminals. The panel is read-only: nothing in it changes a file.

- A tree of folders and files, and one file at a time with syntax colors, line numbers, and search (`Ctrl+F`). Characters that cannot be seen, such as ones that change the direction of text, are marked with their numbers. All of it is shown as text: nothing in a file is run or rendered.
- The open file is read again when it changes on disk, and the line that you are reading stays in place. A file that is deleted stays on screen, with a note.
- **Go to file** (`Ctrl+P` in the panel, not in a terminal) searches files by name. It leaves out what Git ignores.
- A path in a terminal, such as `src/cart.ts:42`, is a link if it is a file of the project: a click opens it at that line.

#### Open in an editor

To change files, open them in VS Code, Cursor, or Zed. The button with the arrow at the top of the panel opens the project, and the one above an open file opens that file at the line that you are reading. Right-click a file or folder in the tree, or a project in the sidebar, for the same. The editor always gets a new window, and FoxTerm remembers which one you used last.

- FoxTerm looks for the editors in the usual places and on `PATH`, but never inside your project folders. Choose another program in **Settings > General**. On Windows, it must be an `.exe` file.
- VS Code and Cursor cannot go to a line in a file with a colon in its path.
- A project of another computer opens [through FoxTerm](docs/remote-access.md#open-a-project-of-the-host-in-an-editor), in the editor on this computer. This is off until you allow it on both.
- Agents cannot open an editor.

#### Go to definition, information, and errors

For Go, and for TypeScript and JavaScript, the panel can also ask a language server. This is off until you turn it on for a project with the **Language support** button of the panel. **A language server can run code from the project**, so only turn it on for a project that you trust. The dialog shows what would run, and from where.

- FoxTerm installs and downloads no server. It looks for them outside of your project folders. Go needs `gopls` and the `go` command (`go install golang.org/x/tools/gopls@latest`). TypeScript needs version 7 or newer, installed with npm or pnpm so that its `tsc` is on `PATH` (`npm install -g typescript`).
- Errors and warnings are underlined. **F8** and **Shift+F8** go to the next and previous one, and the count above the file opens the list (`Ctrl+Shift+M`).
- **F12**, or `Ctrl`+click, goes to the definition. Rest the pointer on a name, or press `Ctrl+I` with the cursor on it, for information about it. On macOS, it is `Cmd` in the place of `Ctrl`.
- A definition outside of the project, such as in the standard library, is not opened: you only see its path.
- You turn it on for the folder that the project is in, and for the programs that you were shown. Another folder or another program needs your permission again. Agents cannot turn it on.
- A server only runs while it is used: it is stopped when the panel is closed, after 5 minutes without a question, and when FoxTerm quits. At most 3 run at a time. `gopls` can use a gigabyte of memory, and its first load of a large project can take more than half a minute.
- Only for projects of this computer. Only Linux has been tested.

#### Limits of the files panel

- Only the first 2 MB of a larger file are shown. Binary files are not shown.
- A file that usually holds secrets, such as `.env` or a private key, stays covered until you choose **Show**. This goes only by the name of the file: a secret in a file with another name is shown. It keeps you from showing one by accident, for example while you share your screen, and it is not a security boundary.
- Nothing outside of the project folder is read, so a link that leads outside of it does not open. A folder that is mounted inside of the project is read. The folder with the browser profiles of FoxTerm is never shown.
- A file with a line of more than 20,000 characters is shown without colors, and what is not UTF-8 is shown as `�`.
- A folder shows at most 5,000 entries, and at most 1,000 open folders and files are watched for changes.

The panel also shows [files of another computer](docs/remote-access.md#read-files-of-the-host), where it has some limits more. Only Linux has been tested.

### Remote access

FoxTerm can show the projects and terminals of another computer of yours. They connect over HTTP/3, and need no ssh server. Turn on **Settings > Remote access** on that computer, then choose **Add computer** in the sidebar of this one. Both must be signed in to the same organization with your account, or be in the same local network or VPN. [The guide](docs/remote-access.md) explains how to set it up, and what it does and does not protect.

You can also [open a port of that computer](docs/remote-access.md#open-a-port-of-the-host), such as a dev server, on `localhost` of this one. It is only open while you turn it on.

On Linux, you can [open the screen of that computer](docs/remote-access.md#open-the-screen-of-the-host) too, and use its mouse and keyboard. You set this up there once, and can stop it at any time. It is new. Between two computers, only copying files has been tried so far.

A computer that you approve can answer permission dialogs and open shells. Its AI agents can do nothing until you allow it, for all projects or for the ones you choose. [They can then open sessions there](docs/remote-access.md#let-agents-use-another-computer), but every permission dialog waits for you, and so does every prompt, unless you turn that off for the computer. Only Linux has been tested. Agents on another computer have only automatic tests so far, and ports have also only been checked on one computer that played both parts.

### Browser

**Open page** in the header of a project opens a web page, such as `localhost:5173`, in a window of Google Chrome or Brave. Only `http` and `https` addresses are opened. The window is not inside FoxTerm: pages never run in the FoxTerm window.

The window uses a profile of FoxTerm. A profile keeps its own logins, cookies, and history, so you sign in once in each, also after FoxTerm and the browser have been closed. Make, rename, and delete profiles under **Settings > Browser**. Deleting one deletes all its logins, and is refused while its browser is open.

**Open page** also lists the profiles that you already have in Chrome, Brave, or Edge, with the account that each is signed in with. The page then opens in your own browser, with the logins that you have there. FoxTerm finds these profiles by itself: it reads the list that the browser keeps for its profile menu (`Local State`), and nothing inside of the profiles. It does not copy or change them. Agents cannot use them, and neither can the browser panel.

FoxTerm installs and downloads no browser. On Windows, it uses Microsoft Edge if neither Chrome nor Brave is installed. Edge signs its profiles in with your Windows account by default, so a new profile in it may not be empty. **Other…** takes another program, which must be based on Chromium. Browsers from Snap or Flatpak are not supported, because their sandbox cannot reach the profiles. Without a browser, **Open in default browser** opens the page without a profile of FoxTerm.

For a project on another computer, the browser still runs on yours, so `localhost` is yours. [Open a port of that computer](docs/remote-access.md#open-a-port-of-the-host) to reach a server there.

Only Linux has been tested.

#### The browser panel

**Preview** in the header of a project shows a web page beside the terminals. It is a preview with limits, not a browser inside FoxTerm: Chrome or Brave runs without a window, sends pictures of the page, and takes your mouse and keys. The page itself never runs in the FoxTerm window. Choose the profile at the top of the panel. A profile for agents shows what its agents do, and you can click and type there too: **they see it**.

While the page has the keyboard, all keys go to it, also `Tab`. Press `F6` or `Ctrl+L` to get back to the address field.

**Open in window** opens the page in a real window of the browser. What you have typed in the page and not saved is lost. Use it for what a picture cannot do:

- Sign in. Pages can tell that the browser has no window (`HeadlessChrome`), and some refuse to sign you in.
- Drop-down lists (the arrow keys work), date and color pickers, file dialogs, the menus of the browser, tooltips, and drag-and-drop. The pointer does not change its shape over links or text.
- Downloads, which the panel refuses, and questions of a page that ask you to type.
- Input methods such as IBus or Windows IME: the text reaches the page when you finish it, but you do not see it while you compose it.

The pictures are at 100% scale, so they are not sharp on a high-density screen, and at most about 30 a second. A page that moves all the time costs much CPU. No pictures are sent while the panel is hidden, but the page goes on running, and **its sound goes on playing**: close the panel to stop it. Closing the panel closes the browser, unless an agent or a window of yours is using it.

#### Let agents use a browser

A profile made for **You and agents** can also be given to the AI agents of the projects that you choose. This is off until you allow it with its **Agents…** button. Agents can then open pages, click, type, upload files, take screenshots, and read the console and network requests, with the tools of [chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp).

1. Under **Settings > Browser**, make a profile for **You and agents**. Sign in to your websites with **Open**, then close the browser window.
2. Choose **Agents…** on that profile, and the projects.
3. Download the browser tools there. This needs Node.js 20.19, 22.12, or 23 or newer, and npm.
4. Open the session again. It now has the tools. While it uses the browser, the header of the project says **Browser in use by** its name, with a **Stop** button. Stop cuts off every session that has the profile, until you open it again.

**Read this before you allow it.**

- **Agents are not asked again.** They can read and use everything that the profile is signed in to, also in sessions that ask before other actions. In the `auto` mode of Claude Code and of Codex, the automatic reviewer does not check what they do in the browser either.
- **A web page can mislead an agent** (prompt injection): text on a page can tell it to open your mail, copy what it reads to another website, or change something in an account. Nothing in FoxTerm reliably stops that. **Do not sign in to important accounts in a profile for agents**, such as email, banking, cloud or admin consoles, or a password manager. Use test accounts where you can.
- **Agents can open every website**, except those that you ban under **Settings > Browser**. A ban is for the names and addresses that you list, not for other names of the same server. While the list is not empty, the browser of agents does not use the proxy of your system.
- What agents read, also in screenshots, becomes part of the conversation, which goes to the AI provider.
- Agents can upload any file of their project folder into a page. The rules of your CLI about which files it may read do not apply to that.
- While agents control a browser, **they can see what you open and type in it**. **Open** and **Open page** warn you then.
- FoxTerm closes the browser when the last session that used it has ended. It stays if you opened a page in it with **Open** or **Open page**, and then scripts in its pages go on running until you close the window. A tab that you open in the window itself does not count.
- This is not a sandbox. An agent that can run commands runs as you, and can reach the profiles without FoxTerm.

Agents cannot use Edge, and sessions that agents on your other computers opened never get a browser. A session that you open yourself from another computer does, and the window appears on the screen of the computer it runs on. An AI that uses the [MCP tools](#mcp-tools) of FoxTerm can open a session in an allowed project, which then has the browser too.

### Codex

The first time you open Codex, it shows "Hooks need review" for the hooks of this app, one for each hook event of Codex. Check that the commands point to `foxterm`, then trust them. Codex remembers this, and asks again only if the app moves to another folder, or a new version of it adds a hook. Without the hooks the status still works, but the last answer is not available and the conversation cannot be continued later.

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
| `create_project` | Adds the existing folder `path` as an empty project of an `organization`, with an optional `name`. The agent asks you for the path if you have not given it, and for the organization if you are in several |
| `list_projects` | Lists the projects and their folders, including projects without sessions. If you are in several organizations, also the one that each project belongs to |
| `update_project` | Changes the name of a project with `new_name`, its folder with `path`, or both. Sessions keep running in the working folder they have, but their full names follow the new project name |
| `delete_project` | Removes a project that has no terminals, without touching its folder |
| `start` | Opens a session in `cwd`, with an `agent` (`claude` or `codex`), a `model`, and a `permission_mode` (`manual`, `acceptEdits`, or, for Claude only, `plan`). An omitted `model` or `permission_mode` comes from the settings |
| `resume` | Reopens a `saved` or `ended` session and continues its conversation |
| `rename` | Gives a session a `new_name` within its project. It keeps running and keeps its place on screen |
| `run` | Sends a prompt or slash command and waits for the answer: `input_prompt`, `send`, and `wait` in one call. Asks you to confirm like `send`, and always if there may be other text in the terminal |
| `input_prompt` | Types a prompt or slash command without submitting it; only while `idle` |
| `send` | Asks you to confirm in the app window, unless you turned that off in the settings, then presses Enter; only while `idle` |
| `key` | Presses keys, such as `Up`, `Down`, `Escape`, or `Shift+Tab` to switch the permission mode |
| `wait` | Waits until the session finishes or needs something, then returns the last answer |
| `wait_any` | Waits for up to 20 sessions at once, until at least one of them finishes or needs something |
| `screen` | Reads the screen and scrollback |
| `list`, `stop` | List and close sessions |
| `show` | Shows a session in the app window, over the others of its project with `maximize`. The window does not come to the front, and what you type never moves there. If you have typed in the last seconds, or have the settings or a dialog open, FoxTerm asks you first |
| `list_organizations`, `switch_organization` | Lists your organizations, and changes the one whose projects the window shows. Nothing stops, and agents keep reaching all projects |

Sessions are referred to by their full name, `project/terminal`, for example `online-shop/api`. `start` only takes the terminal name: the session joins the closest project that contains `cwd`, or a new project if there is none. A new project needs an `organization`, also with `start` and `shell_start`: without one, they create nothing and list your organizations. Use `create_project` to choose the project name yourself, or to make a subfolder of a project its own project.

You can turn each tool off in **Settings > MCP**. It then disappears from the list that agents get, also while they are connected, but some AI CLIs only notice that after you reconnect the MCP server.

### Shells for agents

These tools are off by default. Turn them on in **Settings > MCP** if an agent should run something where you can watch it, such as a dev server or tests.

| Tool | Purpose |
|---|---|
| `shell_start` | Opens a shell called `name` in `cwd`. Its title bar says that an agent opened it |
| `shell_run` | Shows you one `command` above the shell. If you choose **Run**, it is typed and run, and the agent gets the screen once it is done. If you choose **Don't run**, nothing is typed |
| `shell_screen` | Reads the screen and scrollback, and whether the shell is `ready`, `running`, or waits for you (`confirm`). Can wait until it is ready |
| `shell_stop` | Closes the shell and ends what runs in it |

- You are asked about every command, also if **Confirm before sending** is off. A command is one line of up to 4,000 characters, and one with hidden characters is refused.
- An agent cannot type anything else. While a program runs in the shell, every command is refused, so an agent cannot answer `sudo`, a yes or no, or a session of `ssh`.
- Agents never see the shells that you open yourself.
- An agent can read everything in a shell that it opened, also what you do there. Do not use it for secrets.

### Tools for the wiki

| Tool | Purpose |
|---|---|
| `wiki_search` | Finds pages of the [wiki](docs/wiki.md) that have all words of `query`. Without `query`, it lists the pages. `parent` limits both to the pages below one |
| `wiki_read` | Reads one page, with the number of its revision |
| `wiki_write` | Proposes a new page, or a change to one that the agent has read. You see what is different in the app window, and nothing is saved until you agree |

- **These and the [messages between agents](#messages-between-agents) are the only tools that sessions inside FoxTerm get.** [Bots](#bots) and agents outside of FoxTerm have the ones for the wiki too, and all of the others. Agents outside of FoxTerm cannot send messages.
- An agent gets the wiki of the organization that its project belongs to, and cannot choose another one. Outside of FoxTerm, the folder that the agent runs in decides that, so it must be in a project.
- You are asked about every change, also if **Confirm before sending** is off.
- What an agent reads goes to the company that runs its model. An Owner or Admin can [keep agents out of the wiki](docs/wiki.md#agents).

### Messages between agents

With these tools, the Claude Code and Codex sessions that you open in FoxTerm can work together: ask Claude to let Codex review a change, for example. They are always there and have no switch in the settings. Both CLIs need the MCP server of FoxTerm, under the name `foxterm`. The limits below for a project and for messages in a row do not count for messages with your [bots](#bots).

| Tool | Purpose |
|---|---|
| `list_peers` | Lists the other open sessions of the project, their status, and what became of the last message to each |
| `send_message` | Sends a `message` to the session `to`. It does not wait: an answer comes back as a new prompt |

- Only sessions inside FoxTerm get them, and only for sessions of the same project on this computer. Sessions that agents on your other computers opened are left out.
- A message is typed into the other session like a prompt, once that session is idle. FoxTerm puts the name of the sender above it. The CLI cannot tell it from a prompt of yours in another way.
- In the sessions that FoxTerm opens, Claude Code and Codex may use `send_message` without asking you. A rule of your own that asks for it or denies it still counts. For Codex, that is one in `config.toml` in your Codex folder. FoxTerm has to find the server `foxterm` there too: otherwise, Codex can ask you.
- If **Confirm before sending** is on, FoxTerm shows you each message between sessions first. If it is off, you are still asked after more than 6 messages in a row without a prompt from you, and if there may be other text in the terminal.
- Up to 10 messages can wait for one session. The title bar shows how many there are: select the number to read or remove them. They are lost when the session or FoxTerm closes.
- **The other agent works with its own permissions**, which can go further than those of the one that asks. A message never answers a permission dialog.

### Tools for other computers

An agent outside of FoxTerm always has `remote_list`. It gets the others if you have added another computer under [Remote access](#remote-access). If you add the first one while the agent is running, they come when it calls `remote_list`; if they do not, reconnect the MCP server in your CLI. They only work in projects that you allow on that computer.

| Tool | Purpose |
|---|---|
| `remote_list` | Lists your other computers, the projects that agents may use there, and the sessions that agents opened from here |
| `remote_start` | Opens a session called `name` in a `project` on a `computer`, with an `agent`, a `model`, and a `permission_mode` as for `start`. If `auto` or `default` is chosen in the settings there, the session gets `manual` |
| `remote_run` | Sends a prompt or slash command and waits for the answer: `remote_prompt`, `remote_send`, and `remote_wait` in one call. It replaces text that was not sent yet |
| `remote_prompt` | Writes a prompt or slash command without typing it into the terminal. More text is added on a new line, or replaces the first with `replace` |
| `remote_send` | Shows you all of that text in the app window, on either computer. If you choose **Send**, it is typed and submitted. If not, it is discarded. If you [turned that off](docs/remote-access.md#send-prompts-without-asking) on that computer, it is sent right away, unless there may be other text in the terminal |
| `remote_wait` | Waits until the session finishes or needs something, then returns the last answer |
| `remote_wait_any` | Waits for up to 20 sessions at once, until at least one of them finishes or needs something |
| `remote_read` | Reads the screen, up to 200 lines of scrollback, and the text that was not sent yet |
| `remote_stop` | Closes a session that agents opened from here |

These sessions are called `computer:project/terminal`, for example `desktop:online-shop/api`. The name of the computer is the one in your sidebar, in lowercase letters, digits, and hyphens.

### Status

The status is not derived from the screen text. For Claude Code it comes from hooks installed per session through `--settings`, and the terminal title tells when a dialog was answered. For Codex it comes from the terminal title, which is set to show only the run state, and hooks supply the rest. The statuses are `starting`, `idle`, `working`, `question`, `permission`, `confirm`, `ended`, plus `saved` for sessions that have not been reopened yet. Your own hooks and settings still apply.

## Limitations

- Permission, plan approval, and folder trust dialogs can only be answered in the app window. All MCP input is rejected while such a dialog is open.
- Nothing that an agent types is submitted until you choose **Send** above the terminal, or press Enter in it yourself. If you choose **Don't send**, the text stays typed. You can turn this off in the settings. `run` then still asks you if there may be other text in the terminal. Agents then cannot open the list of slash commands by typing only `/`, because nobody would check which command they choose. The `key` tool can press Enter only in a multiple-choice question of Claude Code.
- Claude Code tells only through its terminal title that a permission was granted. If the title is turned off, or a new version changes it, the status stays `permission` until the tool finishes running. Tested with Claude Code 2.1.358.
- Codex questions are shown as `permission` too, so only the user can answer them.
- For Codex, the notification that a turn has finished needs its `Stop` hook, so approve the hooks with `/hooks`. The terminal title does not tell a finished turn from one that you interrupted, so approve the `Interrupt` hook too, or an interrupted turn may be reported as finished.
- Desktop notifications about another computer only come while it is connected, and with an earlier version of FoxTerm there, not for turns that have finished or failed. Windows cannot take one away, so old ones stay in its notification center. So far, only automatic tests on Linux have checked notifications: nobody has tried them on a real desktop, and nothing has been tested on Windows. [More in the guide](docs/notifications.md).
- The Codex status depends on the format of its terminal title. If a new version changes it, sessions stay `starting` and MCP input is rejected. Tested with Codex 0.180.0.
- The `auto` permission mode, which leaves approvals to the CLI's own classifier, cannot be requested with `start`, and neither can `default`. A `start` without `permission_mode` does use them if you chose one in the settings. An agent can also switch a session to it with `Shift+Tab`, without asking you. An `auto` session can be used and resumed over MCP.
- A mode chosen with `Shift+Tab` is not saved: a session that is reopened starts in the mode it was created with. A Claude Code session created with `default` is different, because Claude Code then restores its mode itself.
- The shells that you open are not visible over MCP, because typing in a shell would bypass permission dialogs. Agents can only use [shells of their own](#shells-for-agents), if you turn that on.
- In a shell of an agent, FoxTerm does not know whether a command has failed. It sees a program by the process that takes the input: what the shell does itself, such as `read` or a loop, does not count as a program, and neither does one that takes the place of the shell with `exec`. The shell still replaces aliases and `!!` in the command that you have read. On Windows, a program that the shell has opened in a window of its own counts as running until you close it. This has only been tested with bash on Linux.
- On another computer, an agent only reaches the sessions that agents opened from the computer it runs on, in projects that you allow there. It cannot press keys, reopen or rename sessions, or change projects there.
- What a session shows can contain instructions that are meant to mislead the agent that reads it, for example from a file or a web page. Results from another computer are marked as data, but that does not stop this reliably.
- A project that still has terminals, including shells, cannot be removed over MCP. Remove it in the app window, or close its terminals first.
- The `!` prefix and commands such as `/permissions` or `/config` are rejected over MCP because they can bypass or change permissions. For Codex, only a short list of slash commands is allowed.
- [Bots](#bots) use the programmatic mode of Claude Code and the `app-server` of Codex, which Codex calls experimental. If a new version changes them, a chat stops and says why. A request that FoxTerm does not know is always refused. You cannot attach files or images to a message yet. Tested with Claude Code 2.1.358 and Codex 0.180.0 on Linux.
- These guards prevent accidents and are not a security boundary. Other processes of the same user can still find another way.
- Inside a session, this MCP server only offers the [tools for the wiki](#tools-for-the-wiki) and for [messages between agents](#messages-between-agents), so that sessions cannot spawn sessions endlessly. [Bots](#bots) get the other tools too.

## Files and environment variables

| System | Socket and log | Project list and settings |
|---|---|---|
| Linux | `$XDG_RUNTIME_DIR/foxterm/`, or `/run/user/<uid>/foxterm/` if the variable is not set | `~/.config/foxterm/` |
| Windows | `%LOCALAPPDATA%\foxterm\` | `%APPDATA%\foxterm\` |

The project list is `projects.json`, and the settings are `settings.json`. If you use remote access, the folder `remote` has its keys, lists, and log. The folder `wiki` has a copy of the [wiki](docs/wiki.md) of each organization, and what you have not saved there. The folder `boards` has the same for its [boards](docs/board.md).

`checks.json` has the [checks](#checks) of your projects.

The folder `bots` has your [bots](#bots), what was said in each chat, and the folders of bots for chats without a project. [If you want](#bots-on-all-your-computers), a server has the bots and chats too.

`worktrees.json` lists the [worktrees](#worktrees) that FoxTerm made. They are in the folder `worktrees`: in `~/.config/foxterm/` on Linux, and in `%LOCALAPPDATA%\foxterm\` on Windows.

Browser profiles, with their logins, are in the folder `browser`: in `~/.config/foxterm/` on Linux, and in `%LOCALAPPDATA%\foxterm\` on Windows.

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

FoxTerm is licensed under the [Apache License 2.0](LICENSE). It includes third-party software under other licenses, listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). The folder [`server`](server) is not part of the app, and is licensed under the [GNU AGPL 3.0](server/LICENSE).

FoxTerm is an independent project. It is not affiliated with or endorsed by Anthropic or OpenAI. Claude and Codex belong to their respective owners.
