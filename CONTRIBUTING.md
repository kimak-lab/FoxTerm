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

A development build works without an [organization](docs/organizations.md#foxterm-needs-an-organization). Set `FOXTERM_DEV_LOCK=1` too, to see how a release is locked without one. [Boards](docs/board.md) are only there with `FOXTERM_BOARD=1`, until sprints are ready.

If you cannot run a change on one of the systems, at least check that the code compiles for it:

```bash
GOOS=windows CGO_ENABLED=0 go vet . ./internal/...
GOOS=darwin CGO_ENABLED=0 go vet -tags purego . ./internal/...
```

## Structure

The code has layers, and imports only go inwards, to the domain:

| Layer | Contents | May import |
|---|---|---|
| `internal/domain` | Types and rules, and the interfaces (ports) for what they need from outside | `domain`. No other modules, and nothing of the system: no `os`, `os/exec`, `net`, or `syscall` |
| `internal/usecase` | What the app does, with those ports | `domain`, `usecase`, under the same limits |
| `internal/adapter` | The ways into the app: the window, the control socket, MCP, and remote access | `domain`, `usecase`, `adapter`. None of them runs a program |
| `internal/infra` | What does the work on this system: terminals, files, Git, browsers, language servers | `domain`, `infra` |
| `internal/bootstrap` | Puts it all together. `main.go` calls it with what is built into the binary | everything |

`internal/arch_test.go` checks this. Tests may import what they like. If an adapter or a use case needs something from the system, add a port to the domain, implement it in `infra`, and connect the two in `bootstrap`.

| Location | Contents |
|---|---|
| `internal/domain/session` | Projects, terminals, their status, and the input guards |
| `internal/domain/shared` | The authority of the shared draft that several people write together. It knows nothing about the network |
| `internal/domain/notify` | Which terminals the user sees, and when to tell them about a session that needs them |
| `internal/domain/delegate` | What agents can ask of another computer: the types that `control`, `mcpserver`, and `remote` share |
| `internal/domain/editor` | What an editor is started with to open a project, also one on another computer |
| `internal/domain/access` | Which devices may connect, and what each may do |
| `internal/domain/bot` | Bots and their chats, what an AI CLI without a terminal tells and is told, and which bot a process belongs to |
| `internal/domain/agenttools` | The MCP tools, their groups, and which ones are on by default |
| `internal/domain/shown` | What agents can do with the window, and all that they know about organizations: their names, which one the window shows, and which one a project belongs to |
| `internal/domain/org` | The servers that the user is signed in to, and what their addresses and invitations look like |
| `internal/usecase/sessions` | The running terminals: starting them, typing, control, and storing projects |
| `internal/usecase/{devices,worktrees,notices}` | Approved devices, worktrees of sessions, and what notifications say |
| `internal/usecase/checks` | The checks of projects: running them, and whether a result still counts |
| `internal/usecase/bots` | The bots of the user: their chats, permissions, the queue, and when a program starts and ends |
| `internal/usecase/orgs` | Signing in to servers, managing organizations there, keeping up with them, and whether FoxTerm is locked |
| `internal/usecase/guests` | What is shared with whom, and who is still a member. Its files are what decides about access |
| `internal/adapter/ui` | The window, the tray, notifications, and the API for the page. The page can call every exported method of a service |
| `internal/adapter/control` | The socket between the app, `mcp`, and `hook` |
| `internal/adapter/mcpserver` | MCP tools |
| `internal/adapter/webguard` | Which calls of the page reach Go, and which pages the window may show |
| `internal/adapter/remote` | Remote access: the connection (`h3`, `wire`, `api`), and both sides of it (`host`, `client`). The host and client tests use a Unix socket, or HTTP/3 with `TEST_H3=1` |
| `internal/adapter/editorgate` | Which editors on this computer may connect to another one, and the ssh that they speak with FoxTerm |
| `internal/infra/{pty,emulator,agentcli,procenv}` | Running programs in a terminal (a PTY on Linux and macOS, ConPTY on Windows), reading their screen, and the commands and environment of the AI CLIs |
| `internal/infra/{botcli,botfiles}` | Claude Code and Codex without a terminal, for bots, and the stored chats |
| `internal/infra/{browser,lsp,worktree,screen,files}` | Browsers and their profiles, language servers, Git worktrees, sharing the screen, and reading files |
| `internal/infra/{editorgate,editorhost}` | The socket for editors, which program is behind a connection, and the settings of ssh. On the host: the shell and the files for them |
| `internal/infra/{editor,programs}` | Editors that projects open in, and finding and starting programs of the user, which browsers use too |
| `internal/infra/{storage,settings,hostkeys,socket,update}` | Stored files, the settings, the keys of remote access, the place of the socket, and signed releases |
| `internal/infra/orgserver` | Requests to the servers, and the browser that comes back from a sign-in |
| `internal/infra/local` | The ports of the sessions, put together for this computer |
| `internal/fakecli`, `internal/attack` | Only for tests: the fake Claude and Codex, and the attacker page. They are in no layer, and not in the app |
| `build` | Icons, the release key, and the files that macOS and Windows need in the app |
| `frontend` | SvelteKit UI (SPA) with xterm.js and [shadcn-svelte](https://shadcn-svelte.com) |

Two folders have Go modules of their own:

| Folder | What it does | License |
|---|---|---|
| [`protocol`](protocol) | What the app and the server send each other, and how they prove it. Only the standard library, without the system | Apache 2.0 |
| [`server`](server) | [FoxTerm Server](server/README.md), which people install themselves. It is not ready | **AGPL 3.0** |

The server may use `protocol`, but nothing in the app or in `protocol` may import or copy code of `server`: `internal/arch_test.go` checks the imports. Run its tests with `wails3 task test:server`, which needs Docker.

`frontend/src` has layers too, which `frontend/test/layers.test.mjs` checks. They go from `routes` to `lib/components`, `lib/state`, `lib/infra`, and `lib/domain`:

| Location | Contents |
|---|---|
| `lib/domain` | Rules without a page, which the tests run in Node. Of packages, they only use types |
| `lib/infra` | The Go services (`backend.ts`), events (`events.ts`), the runtime of Wails (`desktop.ts`), and the editor |
| `lib/state` | What the page knows and shows |
| `lib/components` | Components, by feature. The ones in `ui` come from shadcn-svelte: add more with `npx shadcn-svelte@latest add <name>` |

Only `lib/infra/backend.ts` and `lib/domain/types.ts` import the bindings, and only `lib/infra` imports `@wailsio/runtime`.

`frontend/bindings` is generated from the Go services and is not committed.

## What protects the page

The page can type into terminals, so text that became a script or a call to Go could run commands. Show text from outside as text, never as HTML. Three things narrow the damage of a mistake there. None of them replaces that rule.

**The Content Security Policy** limits what the page runs and loads: only its own scripts, without `eval` or inline event handlers, nothing from other addresses, and no frames or objects. It does not limit where the window goes, or requests that markup makes to the app itself. It is set in one place, the `csp` option in `frontend/vite.config.ts`. SvelteKit writes it into `index.html` with the hash of its inline script, and sends it as a header in `wails3 task dev`. It is relaxed only where something needs it:

- `style-src 'unsafe-inline'`: xterm.js makes style elements and sets style attributes. So markup can still change how the app looks.
- `img-src data:`: Vite puts small images, such as the logo, into the page as data URLs.
- `connect-src ws://localhost:<port>`, in development only: Vite reloads the page over it.

**`webguard.Middleware`** limits who can call Go. The page calls Go on a path of its own address, and in desktop builds Wails 3.2.0 also answers there to a plain `GET`, so to an image in the markup. The middleware only lets through a `POST` with the header of the Wails runtime, and not from another origin. It does not stop a script that runs in the page: that is what the policy is for.

**`webguard.KeepOnOwnPages`** keeps the window on the page of the app, at `/`, whatever tries to leave: a link, markup, a script, or something dropped on the window. Another window would need the same call. To open a web page, call `Browser.OpenURL`: a plain link does nothing. On Windows it also blocks new windows and downloads. It does so through a part of Wails that is not public, and a test in `internal/adapter/webguard` checks it against the version in use.

**Web pages from outside are never loaded in a window of FoxTerm**, not in the window, not in an `iframe`, and not in another web view: they open in a browser of their own. `internal/infra/browser/pages_test.go` reads the source for what would change that, such as a window with another address than `/`, an `iframe` in `frontend/src`, or a port that a page in a browser could reach. It runs with `wails3 task test`.

After every update of Wails, and after a change to `internal/adapter/webguard`, also run the attacker page on each system, or say which one you checked:

```bash
go run ./internal/attack/probe
```

It is a small Wails app with a decoy function, and it tries to call that function from a page in an ordinary window, which succeeds and so shows that the test works, from a page in a window with `webguard.Middleware`, by sending a guarded window away, and from the page in Chrome or another browser, started as FoxTerm starts it. It needs a display, and shows a small window. On Linux, `gtk4-broadwayd :9 &` and then `GDK_BACKEND=broadway BROADWAY_DISPLAY=:9` before the command run it without one. The program is no part of the app.

To change the policy, edit `frontend/vite.config.ts` and the expected directives in `csp_test.go`, build, and run `go test .`, which `wails3 task test` does not do. Then use the parts of the app that you changed, with the console of the web view open: it reports what the policy refused ("Refused to …"). The webviews differ, so check on each system, or say which one you checked. Do not add `'unsafe-inline'` or `'unsafe-eval'` to `script-src`, and put nothing that loads or runs before `%sveltekit.head%` in `frontend/src/app.html`, because the policy does not cover it.

## Rules to keep in mind

- The protocol in `internal/adapter/control` must stay compatible with the previous release, because MCP servers that are already running keep using the old version after an update.
- Agents must not be able to answer permission dialogs, reach a shell of the user, or change settings over MCP. Add a test when you change these guards.
- An agent only reaches shells that it opened itself (`internal/usecase/sessions/agentshell.go`), if the user has turned on the tools for them, which are off by default. The user is asked about every command and sees all of it, whatever the other settings say. Never add a tool that types or presses keys there, and never type while a program runs: that could answer a question that is for the user. If `Process.AtPrompt` is not sure, it says no.
- `internal/domain/agenttools` lists every tool of the MCP server, or `TestEveryToolIsInTheSettings` fails. The app refuses a tool that is off, not the MCP server, which can be older: each new operation of `internal/adapter/control` needs an entry in `toolsOf`, or in `noTool` if it is not for agents. The MCP server only reads the settings, and never writes or moves the file.
- A repository can name programs that Git runs: hooks, also from config, filters, `core.fsmonitor`, and transports. `internal/infra/worktree` runs Git only through `Store.git`, which turns them off, and its tests use a hostile repository. Run them with `FOXTERM_TEST_GIT` set to a newer Git too, if your Git is older than 2.54.
- `internal/infra/worktree` deletes files. It only ever removes a folder that it made, right after showing the user what is in it, and never a branch without a question of its own. Agents and other computers must not reach it.
- Agents must not reach remote access either: `internal/adapter/mcpserver` and `internal/adapter/control` must not use the packages for remote access or the settings of any layer. They only reach other computers through the interface in `internal/domain/delegate`, which must never get anything for approving devices, allowing agents, settings, or raw input to a terminal.
- Organizations are only for the user, in the app window: nothing that agents or the devices of the user reach may use `internal/domain/org`, `usecase/orgs`, `usecase/guests`, or `infra/orgserver`. There are two exceptions. One is what `internal/domain/shown` has: an agent can read the names of the organizations and which one a project belongs to, and choose the one that the window shows. The other one is the wiki, as the next point says. Never add anything to `shown` that gives access, or that does something on a server. Without a sign-in, the app sends nothing to any server.
- Agents reach the wiki only through the interface `Agents` in `internal/domain/wiki`. The app decides which organization it is, from the session or folder of the caller, and never takes it from the agent. `wiki_write` always asks the user, who sees exactly what is saved. Sessions inside FoxTerm get these tools and the ones for messages, and no others: a test compares the list exactly.
- Boards are only for the user, in the app window. Nothing that agents or other computers reach may use `internal/usecase/board`, which `TestOnlyTheWindowUsesBoards` tests. An image from the server is checked and drawn again by `internal/domain/picture` before the window shows it. The wiki and the boards follow the server with the same code, `internal/usecase/mirror`: run the tests of both after a change.
- FoxTerm is locked without an organization. `orgs.Service.Lock` is the only place that decides it, and everybody else asks the `Door`. Every new method of `sessions.Manager` that shows or changes a terminal asks `Locked` first, or `TestLocked` fails, and so does every operation on the control socket that is not in `whileLocked`. Locking never ends a program or deletes anything, and an update must always work while FoxTerm is locked. No address of a server is built in.
- Which organization a project belongs to (`internal/usecase/guests/homes.go`) stays out of `session.Project`, which other computers get. Agents on this computer get only its name, in `list_projects`, and cannot change it. Choosing an organization, in the window or with the `switch_organization` tool, only hides projects. Never use it to decide about access. Agents get nothing else about organizations: `OrganizationsService` stays with the UI.
- Members of an organization are guests, not devices. What they can ask is only the list `guestOps` in `internal/adapter/remote/host/guest.go`, and each operation checks the project each time, also before every update that it sends. Never send a guest a type that is made for the user: a field that is added later would leak. `api.SharedProject` and `api.SharedTerminal` have the few that they may see. Nothing from a server may add access: only the window calls `guests.Store.Give`.
- Whoever comes over the internet gets nothing but `api.Approval` until the owner has let the device in, see `internal/adapter/remote/host/approve.go`. This computer calls the relay only while `guests.Store.OnInternet` says so, and never opens its own port to public addresses. The way without the relay (`h3/hole.go`, `host/direct.go`) uses a new port for one connection of a device that was let in, and ends with the connection through the relay, which hears first that somebody was removed.
- The screen for guests is `access.ScreenGrant`, never part of a role: it shows everything. A connection for it is made with `FeatureScreenOnly` and has only `guestScreenOps`, and the others never have those. `screenUser` in `internal/adapter/remote/host/screenuser.go` tells a guest from a device of the owner. Guests get no clipboard, and nothing on a locked screen. Without `Control`, a guest only watches what the user has started to share (`byHost`), and the grant ends with that.
- Other computers of the user can come through a relay too, see `internal/adapter/remote/host/owndirect.go`. Then only the keys of the two computers count, never a certificate or anything else from the organization, and nothing can be enrolled that way.
- What is in `protocol/testdata` of a released version is never changed: servers and apps are not updated at the same time. Each query of the server for an organization runs in `store.In` with its scope, and each new table needs row-level security, or the server does not start.
- Every operation in `internal/adapter/remote/host` needs a right in `internal/domain/access`, and a test that a device without it is refused. The ones for agents start with `agent-`. They must also check the project, both before they act and before they return what a session shows, and answer the same for what is not allowed as for what does not exist.
- The user must see all of the text of an agent on another computer before it is typed, unless they turned that off for the computer, in the window of the host. Also then, ask if there may be other text in the terminal. No operation of a device or an agent may change this choice. Do not trust text from another computer: clean it on the computer that receives it, and keep it between the markers in the results of tools. What has to be outside of them must be short, and the result must say that it is data.
- A language server can run code of its project, so `internal/infra/lsp` only runs one that the user has allowed in the app window: nothing that agents or other computers reach may use it. Go alone speaks to the servers and builds their settings, and never sends `workspace/executeCommand`. What a server says comes from the files of the project: show it as text, never as HTML or Markdown.
- `internal/adapter/remote/wire` and `internal/adapter/remote/api` must stay compatible with the previous release, or raise the version of the protocol, because the two computers are not updated at the same time.
- Only the user may run the check of a project, in the app window: it runs code that an agent may have just written, outside of its sandbox. Nothing that agents or other computers reach may use `internal/usecase/checks`, which `TestOnlyTheWindowRunsChecks` tests, and the command stays out of `session.Project`, which others get.
- Only the user may use bots, in the app window, and only the user answers what they ask. Nothing that agents or other computers reach may use `internal/usecase/bots`, which `TestOnlyTheWindowUsesBots` tests: they only learn from `internal/domain/bot` that a process is a bot. A bot gets the tools for the wiki and no others, and a test compares that list exactly. Without that check, it would count as an agent from outside and could start sessions.
- `internal/infra/botcli` turns both AI CLIs into the same events. Its tests replay recordings of the real ones in `testdata`: remove names, paths, and accounts before you add one. Refuse each request that it does not know, and never guess that something is allowed. A card that cannot show everything can only be denied. Never pass `--bare` to Claude Code, which does not use the login of the user, and never read that login.
- Only the user may open an editor, in the app window: it runs a program, and a window that an agent opens could run code of a project. Nothing that agents or other computers reach may use `EditorService` or `internal/infra/editor`. The page only names an editor and a project: Go finds the program, the folder, and the address of the other computer.
- Code for one system goes in files such as `lock_windows.go` and `lock_unix.go`, or behind a check of `runtime.GOOS` if it compiles everywhere.
- Never change `build/release.pub` or its copies in `install.sh`, `install.ps1`, and the README. Installed apps only accept updates signed with that key.
- If you add, remove, or upgrade a dependency that ends up in the binary, update [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). Its license must allow use in an Apache 2.0 project.

## Languages

The app is in English and Indonesian. English is the text in the code, and each other language is a catalog that is looked up with it. What agents, other computers, the command line, logs, and FoxTerm Server write stays English.

| Where the text is | What to do | What fails without it |
|---|---|---|
| The page | Write it as `t('…')`, `t('{name} is here', { name })`, or `tn(count, one, other)` from `lib/domain/i18n`, and add it to the catalog of that part in `lib/domain/i18n/id` | `npm run check`, and `test/i18n.test.mjs` |
| An error or a message that Go writes | Write it in English as before, and add the format, such as `Cannot read %s: %w`, to `lib/domain/i18n/messages.id.json`. The page shows it with `errorText` or `tm` | `internal/locale_test.go` |
| What Go shows by itself: notifications, the tray, file pickers | Write it as `locale.T(lang, "…")`, and add it to `internal/domain/locale/id.go` | `internal/locale_test.go` |

Put a whole sentence into one text, because other languages order words differently. Do not call `t` once and keep the result: the user can change the language while the app runs. Keep the English text as the key, and translate it where it is shown.

A new language needs a value in `internal/domain/locale`, its catalogs, and a button in Settings > General.

## Pull requests

- Keep each pull request to one change, and explain why it is needed.
- Add or update tests for changes in behavior, and update the README if users will notice them.
- Make sure that `wails3 task test` passes. CI does not run it for pull requests, so say in the pull request on which systems you ran it.
- Write commit messages as [Conventional Commits](https://www.conventionalcommits.org), such as `fix: show the app icon in the taskbar`.
- Write code, comments, documentation, and UI text in English.

Unless you state otherwise, any contribution you intentionally submit to this project is licensed under the [Apache License 2.0](LICENSE), as described in section 5 of that license. The folder `server` is the exception: contributions to it are licensed under the [GNU AGPL 3.0](server/LICENSE).

## Releases

This part is for maintainers. GitHub Actions only builds and tests tags such as `v1.2.3`, on Linux and Windows, on amd64 and arm64. To check a branch before you tag it, run the workflow by hand: `gh workflow run build.yml --ref <branch>`. The binaries are attached to the workflow run for 14 days.

To publish a release, push a tag, then approve the `release` job in GitHub Actions. The tag is the only source of the version, so there is no version to change in the code:

```bash
git tag v1.2.3
git push origin v1.2.3
```

A tag such as `v1.2.3-rc.1` makes a prerelease. Releases are signed with the `RELEASE_KEY` secret of the `release` environment.

The same approval also publishes the image of the server, `ghcr.io/kimak-lab/foxterm-server`, with the same version. GitHub signs it for this workflow, not with `RELEASE_KEY`. If you run the workflow by hand on `main`, it publishes the image `edge`.
