<img src="build/logo.svg" width="112" alt="AI CLI Interactive" />

# ai-cli-interactive

A desktop app for running interactive Claude Code sessions and shells, grouped by project. It is also an MCP server that lets other agents control its Claude sessions. Built with Wails v3 and SvelteKit.

## Installation

Requires Linux with GTK 4 and WebKitGTK 6.0, and `claude`.

```bash
curl -fsSL https://raw.githubusercontent.com/kimak-lab/ai-cli-interactive/main/install.sh | bash
```

[`install.sh`](install.sh) puts the latest release in `~/.local/bin`, after checking its signature (this needs OpenSSL 3), and adds the app and its icon to the application menu. Nothing is installed if the check fails. To choose a version or another folder:

```bash
curl -fsSL https://raw.githubusercontent.com/kimak-lab/ai-cli-interactive/main/install.sh | VERSION=v1.2.3 INSTALL_DIR=~/bin bash
```

Choose a folder you can write to, so that the app can update itself. Then let Claude Code control the app:

```bash
claude mcp add -s user ai-cli-interactive -- ~/.local/bin/ai-cli-interactive mcp
```

### From source

Also requires Go 1.27+, Node.js, and `wails3`.

```bash
wails3 build
claude mcp add -s user ai-cli-interactive -- "$PWD/bin/ai-cli-interactive" mcp
```

## Usage

Open AI CLI Interactive from the application menu, run `ai-cli-interactive`, or let the `start` tool open it.

- A project is one folder, no matter how many repos are inside it. Each project can hold many terminals: Claude Code or shells.
- Projects and terminals are saved when the app quits. A saved terminal only starts when you click it: Claude continues its last conversation, a shell starts fresh in the same folder.
- All terminals of a project are shown together in a two-column grid. Drag a terminal by its title to move it: to the left or right side of another terminal to place them side by side, or to its top or bottom edge for a row of its own. Drag the dividers to resize, and double-click a title to maximize. The layout is saved too.
- Removing a project closes its terminals without touching its folder.
- Closing the window while terminals are still running only hides it. Run the app again or use the tray icon to bring it back.
- "Stop all terminals and quit" in the tray menu stops all processes.
- In a terminal: `Ctrl+Shift+C` copies, `Ctrl+Shift+V` pastes, and `Shift+Enter` inserts a new line in Claude Code.

## MCP tools

| Tool | Purpose |
|---|---|
| `start` | Opens a session in `cwd`, with a `model` and `permission_mode` (`manual`, `plan`, `acceptEdits`) |
| `resume` | Reopens a `saved` or `ended` session and continues its conversation |
| `send` | Types a prompt or slash command, then presses Enter; only while `idle` |
| `key` | Presses keys, such as `Down`, `Enter`, `Escape` |
| `wait` | Waits until the session finishes or needs something, then returns the last answer |
| `screen` | Reads the screen and scrollback |
| `list`, `stop` | List and close sessions |

Sessions are referred to by their full name, `project/terminal`, for example `online-shop/api`. `start` only takes the terminal name: the session joins the closest project that contains `cwd`, or a new project if there is none.

The status is derived from Claude Code hooks installed per session through `--settings`, not from the screen text: `starting`, `idle`, `working`, `question`, `permission`, `ended`, plus `saved` for sessions that have not been reopened yet. Your own hooks and settings still apply.

## Limitations

- Permission, plan approval, and folder trust dialogs can only be answered in the app window. All MCP input is rejected while such a dialog is open.
- After a permission is granted, the status stays `permission` until the tool finishes running.
- The `auto` permission mode, which leaves approvals to Claude Code's classifier, can only be chosen in the app window. An `auto` session created by the user can still be used and resumed over MCP.
- Shells are not visible over MCP, because typing in a shell would bypass permission dialogs.
- The `!` prefix, Shift+Tab, and commands such as `/permissions` or `/config` are rejected over MCP because they can bypass or change permissions.
- These guards prevent accidents and are not a security boundary. Other processes of the same user can still find another way.
- Inside a session, this MCP server offers no tools, so that sessions cannot spawn sessions endlessly.

## Structure

| Location | Contents |
|---|---|
| `main.go`, `app.go`, `service.go` | Subcommands, the Wails window, and the API for the UI |
| `internal/session` | Projects, storage, PTY, terminal emulator, status, and input guards |
| `internal/control` | Unix socket between the app, `mcp`, and `hook` |
| `internal/mcpserver` | MCP tools |
| `frontend` | SvelteKit UI (SPA) with xterm.js and [shadcn-svelte](https://shadcn-svelte.com). Its components live in `src/lib/components/ui`; add more with `npx shadcn-svelte@latest add <name>` |

The socket and log are in `$XDG_RUNTIME_DIR/ai-cli-interactive/`. The project list is in `~/.config/ai-cli-interactive/projects.json`.

| Variable | Purpose |
|---|---|
| `CLAUDE_BIN` | Path to a different `claude` |
| `AI_CLI_INTERACTIVE_SOCKET` | Name of the folder for the socket and project list, for running a separate instance |

## Development

```bash
wails3 task dev    # hot reload
wails3 task test   # vet, Go tests, and the frontend type check and tests
```

The tests use a fake Claude, so they do not use any quota.

## Updates

A release checks GitHub for a newer version when it opens and every 6 hours. If there is one, a button appears in the sidebar. Nothing is downloaded until you click it and confirm. The app then restarts, which stops all running terminals.

An update is only installed if `SHA256SUMS` is signed with the release key built into the app and the archive matches it. Builds from source never check for updates.

MCP servers that are already running keep using the old version until Claude Code reconnects to them. The protocol in `internal/control` must therefore stay compatible with the previous release.

## Releases

GitHub Actions builds and tests every pull request and every push to `main`. The binaries are attached to the workflow run for 14 days.

To publish a release, push a tag, then approve the `release` job in GitHub Actions. The tag is the only source of the version, so there is no version to change in the code:

```bash
git tag v0.2.0
git push origin v0.2.0
```

Releases are signed with the `RELEASE_KEY` secret of the `release` environment. To verify a download, put `SHA256SUMS` and `SHA256SUMS.sig` next to it and use [`build/release.pub`](build/release.pub):

```bash
openssl pkeyutl -verify -rawin -pubin -inkey release.pub -in SHA256SUMS -sigfile SHA256SUMS.sig
sha256sum -c --ignore-missing SHA256SUMS
```
