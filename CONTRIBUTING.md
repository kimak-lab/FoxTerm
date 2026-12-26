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
| `internal/shared` | The authority of the shared draft that several people write together, and the comments on sessions. It knows nothing about the network |
| `internal/pty` | Running programs in a terminal: a PTY on Linux and macOS, ConPTY on Windows |
| `internal/settings` | The user's settings: storage, defaults, and checks |
| `internal/worktree` | Git worktrees for new sessions: making them, and removing them without losing work |
| `internal/lsp` | Language support of the files panel: finding the language servers, what the user allows, and running and asking them |
| `internal/control` | Unix socket between the app, `mcp`, and `hook` |
| `internal/mcpserver` | MCP tools |
| `internal/webguard` | Which calls of the page reach Go, and which pages the window may show |
| `internal/notify` | Which terminals the user sees, and when to tell them about a session that needs them |
| `internal/delegate` | What agents can ask of another computer: the types that `control`, `mcpserver`, and `remote` share |
| `internal/remote` | Remote access: who may connect (`access`), the connection (`wire`, `api`, `connect`), and both sides of it (`host`, `client`) |
| `internal/fakecli` | The fake Claude and Codex for the tests |
| `internal/update` | Finding and checking signed releases |
| `build` | Icons, the release key, and the files that macOS and Windows need in the app |
| `frontend` | SvelteKit UI (SPA) with xterm.js and [shadcn-svelte](https://shadcn-svelte.com). Its components live in `src/lib/components/ui`; add more with `npx shadcn-svelte@latest add <name>` |

`frontend/bindings` is generated from the Go services and is not committed.

## What protects the page

The page can type into terminals, so text that became a script or a call to Go could run commands. Show text from outside as text, never as HTML. Three things narrow the damage of a mistake there. None of them replaces that rule.

**The Content Security Policy** limits what the page runs and loads: only its own scripts, without `eval` or inline event handlers, nothing from other addresses, and no frames or objects. It does not limit where the window goes, or requests that markup makes to the app itself. It is set in one place, the `csp` option in `frontend/vite.config.ts`. SvelteKit writes it into `index.html` with the hash of its inline script, and sends it as a header in `wails3 task dev`. It is relaxed only where something needs it:

- `style-src 'unsafe-inline'`: xterm.js makes style elements and sets style attributes. So markup can still change how the app looks.
- `img-src data:`: Vite puts small images, such as the logo, into the page as data URLs.
- `connect-src ws://localhost:<port>`, in development only: Vite reloads the page over it.

**`webguard.Middleware`** limits who can call Go. The page calls Go on a path of its own address, and in desktop builds Wails 3.2.0 also answers there to a plain `GET`, so to an image in the markup. The middleware only lets through a `POST` with the header of the Wails runtime, and not from another origin. It does not stop a script that runs in the page: that is what the policy is for.

**`webguard.KeepOnOwnPages`** keeps the window on the page of the app, at `/`, whatever tries to leave: a link, markup, a script, or something dropped on the window. Another window would need the same call. To open a web page, call `Browser.OpenURL`: a plain link does nothing. On Windows it also blocks new windows and downloads. It does so through a part of Wails that is not public, and a test in `internal/webguard` checks it against the version in use.

**Web pages from outside are never loaded in a window of FoxTerm**, not in the window, not in an `iframe`, and not in another web view: they open in a browser of their own. `internal/browser/pages_test.go` reads the source for what would change that, such as a window with another address than `/`, an `iframe` in `frontend/src`, or a port that a page in a browser could reach. It runs with `wails3 task test`.

After every update of Wails, and after a change to `internal/webguard`, also run the attacker page on each system, or say which one you checked:

```bash
go run ./internal/browser/attack/probe
```

It is a small Wails app with a decoy function, and it tries to call that function from a page in an ordinary window, which succeeds and so shows that the test works, from a page in a window with `webguard.Middleware`, by sending a guarded window away, and from the page in Chrome or another browser, started as FoxTerm starts it. It needs a display, and shows a small window. On Linux, `gtk4-broadwayd :9 &` and then `GDK_BACKEND=broadway BROADWAY_DISPLAY=:9` before the command run it without one. The program is no part of the app.

To change the policy, edit `frontend/vite.config.ts` and the expected directives in `csp_test.go`, build, and run `go test .`, which `wails3 task test` does not do. Then use the parts of the app that you changed, with the console of the web view open: it reports what the policy refused ("Refused to …"). The webviews differ, so check on each system, or say which one you checked. Do not add `'unsafe-inline'` or `'unsafe-eval'` to `script-src`, and put nothing that loads or runs before `%sveltekit.head%` in `frontend/src/app.html`, because the policy does not cover it.

## Rules to keep in mind

- The protocol in `internal/control` must stay compatible with the previous release, because MCP servers that are already running keep using the old version after an update.
- Agents must not be able to answer permission dialogs, open shells, or change settings over MCP. Add a test when you change these guards.
- A repository can name programs that Git runs: hooks, also from config, filters, `core.fsmonitor`, and transports. `internal/worktree` runs Git only through `Store.git`, which turns them off, and its tests use a hostile repository. Run them with `FOXTERM_TEST_GIT` set to a newer Git too, if your Git is older than 2.54.
- `internal/worktree` deletes files. It only ever removes a folder that it made, right after showing the user what is in it, and never a branch without a question of its own. Agents and other computers must not reach it.
- Agents must not reach remote access either: `internal/mcpserver` and `internal/control` must not use `internal/remote` or `internal/settings`. They only reach other computers through the interface in `internal/delegate`, which must never get anything for approving devices, allowing agents, settings, or raw input to a terminal.
- Every operation in `internal/remote/host` needs a right in `internal/remote/access`, and a test that a device without it is refused. The ones for agents start with `agent-`. They must also check the project, both before they act and before they return what a session shows, and answer the same for what is not allowed as for what does not exist.
- The user must see all of the text of an agent on another computer before it is typed, unless they turned that off for the computer, in the window of the host. Also then, ask if there may be other text in the terminal. No operation of a device or an agent may change this choice. Do not trust text from another computer: clean it on the computer that receives it, and keep it between the markers in the results of tools. What has to be outside of them must be short, and the result must say that it is data.
- A language server can run code of its project, so `internal/lsp` only runs one that the user has allowed in the app window: nothing that agents or other computers reach may use it. Go alone speaks to the servers and builds their settings, and never sends `workspace/executeCommand`. What a server says comes from the files of the project: show it as text, never as HTML or Markdown.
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
