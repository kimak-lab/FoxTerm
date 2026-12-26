# Contributing to FoxTerm

Thank you for helping. For a small fix, open a pull request right away. For a new feature or a larger change, open an issue first, so that we can agree on the approach before you spend time on it.

Do not open a public issue for a security problem. See [SECURITY.md](SECURITY.md).

## Requirements

- One of these systems:
  - Linux with a C compiler, `pkg-config`, and the development files of GTK 4 and WebKitGTK 6.0
  - macOS 13 or newer with the Xcode command line tools (`xcode-select --install`)
  - Windows 10 version 1809 or newer with the WebView2 runtime. The tests also need a C compiler such as MinGW-w64, for the race detector
- Go 1.27 or newer
- Node.js 24, the version that CI uses
- The Wails CLI, in the same version as in `go.mod`

On Debian or Ubuntu:

```bash
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev
```

Then, in the folder of the repository:

```bash
go install "github.com/wailsapp/wails/v3/cmd/wails3@$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v3)"
```

## Build, run, and test

```bash
wails3 task build    # build bin/foxterm, or bin/foxterm.exe
wails3 task dev      # run the app with hot reload
wails3 task test     # vet, Go tests, and the frontend type check and tests
wails3 task package  # build, and pack a release archive
```

Build once before you run the tests: the Go code embeds the built frontend. The tests use a fake Claude and a fake Codex, so they do not use any quota.

To keep a development build away from the FoxTerm you use every day, give it its own socket, project list, and settings:

```bash
FOXTERM_SOCKET=foxterm-dev ./bin/foxterm
```

In PowerShell, that is `$env:FOXTERM_SOCKET = 'foxterm-dev'; .\bin\foxterm.exe`.

If you cannot run a change on one of the systems, at least check that the code compiles for it:

```bash
GOOS=windows CGO_ENABLED=0 go vet . ./internal/...
GOOS=darwin CGO_ENABLED=0 go vet -tags purego . ./internal/...
```

## Structure

| Location | Contents |
|---|---|
| `main.go`, `app.go`, `platform.go`, `service.go`, `settings.go`, `remote.go`, `update.go` | Subcommands, the Wails window, and the API for the UI |
| `internal/session` | Projects, storage, terminal emulator, status, and input guards |
| `internal/pty` | Running programs in a terminal: a PTY on Linux and macOS, ConPTY on Windows |
| `internal/settings` | The user's settings: storage, defaults, and checks |
| `internal/control` | Unix socket between the app, `mcp`, and `hook` |
| `internal/mcpserver` | MCP tools |
| `internal/notify` | Which terminals the user sees, and when to tell them about a session that needs them |
| `internal/delegate` | What agents can ask of another computer: the types that `control`, `mcpserver`, and `remote` share |
| `internal/remote` | Remote access: who may connect (`access`), the connection (`wire`, `api`, `connect`), and both sides of it (`host`, `client`) |
| `internal/fakecli` | The fake Claude and Codex for the tests |
| `internal/update` | Finding and checking signed releases |
| `build` | Icons, the release key, and the files that macOS and Windows need in the app |
| `frontend` | SvelteKit UI (SPA) with xterm.js and [shadcn-svelte](https://shadcn-svelte.com). Its components live in `src/lib/components/ui`; add more with `npx shadcn-svelte@latest add <name>` |

`frontend/bindings` is generated from the Go services and is not committed.

## Rules to keep in mind

- The protocol in `internal/control` must stay compatible with the previous release, because MCP servers that are already running keep using the old version after an update.
- Agents must not be able to answer permission dialogs, open shells, or change settings over MCP. Add a test when you change these guards.
- Agents must not reach remote access either: `internal/mcpserver` and `internal/control` must not use `internal/remote` or `internal/settings`. They only reach other computers through the interface in `internal/delegate`, which must never get anything for approving devices, allowing agents, settings, or raw input to a terminal.
- Every operation in `internal/remote/host` needs a right in `internal/remote/access`, and a test that a device without it is refused. The ones for agents start with `agent-`. They must also check the project, both before they act and before they return what a session shows, and answer the same for what is not allowed as for what does not exist.
- The user must see all of the text of an agent on another computer before it is typed, unless they turned that off for the computer, in the window of the host. Also then, ask if there may be other text in the terminal. No operation of a device or an agent may change this choice. Do not trust text from another computer: clean it on the computer that receives it, and keep it between the markers in the results of tools. What has to be outside of them must be short, and the result must say that it is data.
- `internal/remote/wire` and `internal/remote/api` must stay compatible with the previous release, or raise the version of the protocol, because the two computers are not updated at the same time.
- Code for one system goes in files such as `lock_windows.go` and `lock_unix.go`, or behind a check of `runtime.GOOS` if it compiles everywhere.
- Never change `build/release.pub` or its copies in `install.sh`, `install.ps1`, and the README. Installed apps only accept updates signed with that key.
- If you add, remove, or upgrade a dependency that ends up in the binary, update [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Its license must allow use in an Apache 2.0 project.

## Pull requests

- Keep each pull request to one change, and explain why it is needed.
- Add or update tests for changes in behavior, and update the README if users will notice them.
- Make sure that `wails3 task test` passes. CI does not run it for pull requests, so say in the pull request on which systems you ran it.
- Write commit messages as [Conventional Commits](https://www.conventionalcommits.org), such as `fix: show the app icon in the taskbar`.
- Write code, comments, documentation, and UI text in English.

Unless you state otherwise, any contribution you intentionally submit to this project is licensed under the [Apache License 2.0](LICENSE), as described in section 5 of that license.

## Releases

This part is for maintainers. GitHub Actions only builds and tests tags such as `v1.2.3`, on Linux and Windows, on amd64 and arm64. To check a branch before you tag it, run the workflow by hand: `gh workflow run build.yml --ref <branch>`. The binaries are attached to the workflow run for 14 days.

To publish a release, push a tag, then approve the `release` job in GitHub Actions. The tag is the only source of the version, so there is no version to change in the code:

```bash
git tag v1.2.3
git push origin v1.2.3
```

A tag such as `v1.2.3-rc.1` makes a prerelease. Releases are signed with the `RELEASE_KEY` secret of the `release` environment.
