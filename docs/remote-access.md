# Remote access

Use the terminals of one of your computers from another one. To let other people watch a project or your screen, see [Share projects with your organization](organizations.md), which is not ready yet. In this guide, the **host** is the computer that runs the terminals, and the **client** is the one you sit at. Both need FoxTerm.

The two apps connect over HTTP/3, without ssh. While remote access is on, the host listens on one port, for UDP and TCP, and only answers computers in your local network or VPN there. [Over the internet](#over-the-internet), both go through the relay of your organization instead. The client opens no port to the network, only [ports on its own `localhost` that you turn on](#open-a-port-of-the-host). The terminals keep running on the host when the client disconnects.

> [!WARNING]
> A client in the list of the host can do everything that you can do in FoxTerm there: type, answer permission dialogs, and open shells. Only approve your own computers. Computers that are signed in to your organization with your account [get in without approval](#over-the-internet).

> [!NOTE]
> Only Linux has been tested, and the connection over HTTP/3 mostly with automatic tests and between two containers on one computer. Between two computers, only [copying files on the shared screen](#copy-and-paste) has been tried, over a local network and a VPN. [Agents](#let-agents-use-another-computer) are newer. So far, only automatic tests have checked them, with stand-ins for Claude Code and Codex. Nobody has tried them in the app with the real ones yet. [Ports](#open-a-port-of-the-host) are newer too. They have only been checked with automatic tests and on one Linux computer that played both parts, not between two computers. The same is true for [files](#read-files-of-the-host), and for most of [the screen](#open-the-screen-of-the-host). Nothing here has been tested on Windows yet, neither as the host nor as the client.

## Requirements

- FoxTerm on both computers, in versions that work together. If they do not, the app says which one to update.
- Both computers signed in to the same organization with the same account, whose server has a relay. Or both in the same local network or VPN, such as Tailscale, NetBird, or WireGuard.
- FoxTerm must be open on the host. The host must be logged in to the desktop, and must not go to sleep. A locked screen is fine, except for [opening the screen](#a-locked-host).

## Set up the host

You can skip this if you only connect [over the internet](#over-the-internet). In a local network or VPN, the connection is faster.

The host listens on port 27443. You can choose another one under **Settings > Remote access**. If you change it later, add the host again on each client, with the new port. FoxTerm does not change your firewall, so let the port in yourself, for UDP and TCP. TCP is only for networks that block UDP.

### Linux

Many distributions have no firewall turned on. With `ufw`, limit the port to your local network, here `192.168.1.0/24`, or to the interface of your VPN, here `tailscale0`:

```bash
sudo ufw allow from 192.168.1.0/24 to any port 27443
sudo ufw allow in on tailscale0 to any port 27443
```

### Windows

Windows may ask whether FoxTerm can use the network when you turn remote access on. Allow it for private networks only. Or make the rule yourself, in PowerShell, run as administrator. This example also has the addresses of Tailscale and NetBird:

```powershell
foreach ($p in 'UDP','TCP') { New-NetFirewallRule -DisplayName "FoxTerm $p" -Direction Inbound -Action Allow -Protocol $p -LocalPort 27443 -RemoteAddress LocalSubnet,100.64.0.0/10 }
```

### Update from version 0.13 or older

These versions used ssh, and cannot connect to newer ones. Update both computers. The devices that you have approved stay approved, and an address such as `name@host` becomes `host` by itself. A name that only `~/.ssh/config` knows does not work anymore: add the computer again with its name in the network or its IP address. FoxTerm does not need the ssh server of the host anymore, so turn that off if nothing else does.

## Connect

1. On the host, open **Settings > Remote access**, and turn on **Let your other computers connect**.
2. On the client, choose **Add computer** at the bottom of the sidebar.
3. Under **Your computers**, choose **Add** next to the host. It lists the computers that are signed in to the same organization with your account. Nobody has to be at the host.

If the host is not in this list, add it by its address, in the same local network or VPN:

1. On the host, choose **Add a device** in **Settings > Remote access**. It now waits for 10 minutes.
2. On the client, enter the name or IP address of the host under **Add by address**, such as `desktop` or `192.168.1.20`. Add the port if you have changed it, such as `desktop:30000`.
3. Both computers show a code. Approve the client on the host, but only if the codes are the same.

The projects of the host now appear in the sidebar of the client, below its own. The client connects by itself from then on, also after an outage.

- Everything that you do with a terminal of another computer says so, for example "Close terminal api on desktop?".
- Whoever types in a terminal decides on its size. Looking at it or clicking in it does not count. In the window of the other computer, a button in the title of the terminal fits it to that window again.
- Each computer arranges its own tiles. The client starts with the arrangement of the host, and arranging a project on either computer then leaves the other one as it is.
- While there is no connection, nothing of what you type is sent, also not later. The host refuses what has been on its way for more than 5 seconds.
- Agents on the client cannot see or control anything on the host, unless you [allow it there](#let-agents-use-another-computer).
- While remote access is on, closing the window on the host only hides it. Quitting the app or updating it stops the terminals.

## Read files of the host

The **Files** panel also shows projects of the host: the folders of a project, and one file at a time, read-only. Both computers need a version of FoxTerm that has this.

On the client, open a project of the host, and choose **Files** at the top. Paths in its terminals, such as `src/app.ts:42`, are links too: a click opens the file at that line.

### What the host has to allow

Turn on **Let your other computers connect** on the host, and approve the client, as in [Connect](#connect). There is no other switch for files: a client that you approve can open a shell on the host, so it can already read them. It applies to every project of the host.

- The choice under **Agents…** has nothing to do with it. Agents get no tool of FoxTerm to read files, neither on the client nor on the host.
- To stop it, [remove the device](#take-access-away).
- The log on the host has `files` once for each project that a client reads over a connection, without the names or the content of files.

### What is read

The host reads the files, and decides what the client gets:

- Only what is in the folder of the project. A link that leads out of it is refused.
- Only folders and ordinary files. A binary file is not shown, and of a file above 2 MB only the beginning.
- A file that usually has secrets, such as `.env` or a private key, stays covered until you choose **Show**, and its content is not sent before. This is only a guess from the name, not a protection.

FoxTerm does not save the files on the client, but what was shown there cannot be taken back.

### When it is read again

Files of the host are not watched for changes, unlike those of your own projects. FoxTerm reads a folder or a file when you open it, and reads what is open again when you choose **Reload**, when a session in the project has finished working, and when the connection is back.

While there is no connection, the panel keeps what it has read and says so. It asks the host for nothing, also not later.

A large file takes a while over a slow connection, and other folders and files wait for it. What you type does not wait for the whole file.

**Go to file**, which searches files by name, only works for projects of the computer that you sit at.

## Open a project of the host in an editor

On the client, VS Code, Cursor, or Zed can open a project of the host, or a folder or file of it: use the button at the top of the **Files** panel, or right-click in its tree or on the project in the sidebar. The editor runs on the client, and changes the files on the host.

> [!NOTE]
> VS Code and Zed have opened a project this way between two Linux containers, with an earlier version of this. Cursor has not been tried after its login, and nothing of it on Windows or macOS.

This is off until both users allow it:

1. On the host, turn on **Editors** for the device under **Settings > Remote access**.
2. On the client, open a project in an editor. FoxTerm asks once for each computer.

> [!WARNING]
> An editor gets a shell on the host and all files of your user there, not only the project. While one is connected, other programs on the client, including agents, may be able to use it to run commands on the host. FoxTerm refuses what does not come from an editor, but cannot stop a program that makes the editor do something. If you do not want that, leave it off.

These editors only know ssh for this, so they start the `ssh` of the client. It does not go to the network: it talks to FoxTerm on the same computer, which carries it over its own connection. The host needs no ssh server.

- FoxTerm adds one `Include` line to `~/.ssh/config` on the client, and removes it when editors are off for all computers. There is no key that another program could copy.
- One click lets one editor connect, within two minutes. That editor can connect again by itself after an outage. FoxTerm asks you about any other that comes without a click, and refuses it without an answer.
- What comes from an AI session, a terminal, or a program that is not an editor is refused, without a question.
- **Stop** ends the connections: on the host under **Settings > Remote access**, and on the client under **Settings > General**. Programs that the editor has left running on the host go on.
- VS Code needs the **Remote - SSH** extension. Cursor and Zed bring what they need. Each of them installs a part of itself on the host when it first connects, for which the host may need the internet.
- There are reports that Cursor does nothing if it is open already. Close it first if that happens.
- What goes wrong after the editor has started only shows in the editor.
- An editor that runs in a sandbox or from an image, such as a Flatpak, a Snap, or an AppImage, may be refused, because FoxTerm cannot tell which program it is.

Only do this with your own computers. The editor can run code of the project on the host, and a host that someone else controls may be able to reach the client through it.

## Let agents use another computer

An AI agent on the client, such as Claude Code, can open Claude Code and Codex sessions on the host, give them prompts, and read their answers. This is off until you allow it on the host, for each device. Both computers need a version of FoxTerm that has this.

### Turn it on

1. On the client, [connect your agent to FoxTerm](../README.md#connect-your-agents). If it was already running when you added your first other computer, ask it to call `remote_list`, which adds the other tools for other computers. If it still does not have them, let it reconnect to the MCP server.
2. On the host, open **Settings > Remote access**, and choose **Agents…** next to the client.
3. Choose what its agents may use, and save:

| Choice | Agents on the client can open sessions in |
|---|---|
| **Off** | Nothing. This is the default, also after you remove a device and approve it again |
| **Chosen projects** (recommended) | The projects that you tick. The list appears when you choose this |
| **All projects** | Every project, also ones that are added later, by you or by an agent on the host |

This can only be changed in the window on the host, not from the client and not over MCP.

Run the agent on the client in a normal terminal, or in a shell of FoxTerm. Claude Code and Codex sessions that FoxTerm opened have no tools of FoxTerm, so that sessions cannot open sessions endlessly. Then ask it, for example: "Use foxterm to let Claude Code on desktop fix the failing test in online-shop."

### What agents can do

- They see the names of the projects that you allow, and the sessions that agents on the same device opened there. They do not see your own sessions, shells, sessions of other devices, folders, or whether there are other projects. They can only find out that a name is already taken in a project that you allow.
- They can open sessions in the folder of such a project, but cannot add, change, or remove projects. At most 4 of their sessions run at the same time for each device.
- They can choose the permission modes `manual`, `acceptEdits`, and, for Claude only, `plan`. Otherwise the one in the settings of the host is used, or `manual` if that is `auto` or `default`.
- They can close their own sessions without asking you, also while these are working.
- Prompts run with the account that is logged in to Claude Code or Codex on the host.

> [!WARNING]
> The choice of projects is not a sandbox. It decides where agents can open sessions, and what they see. A session can reach files outside of its project, as its permission mode and your answers allow.

### What you answer

- **Every prompt**, unless you [turn that off](#send-prompts-without-asking). Above the terminal, FoxTerm shows all of the text that an agent wants to send, and which computer it is from. Nothing is typed into the terminal before you choose **Send**, and Enter in the terminal does not send it. This does not depend on the setting to confirm before sending, which is for agents on the host. If you choose **Don't send**, the text is discarded.
- **Every dialog.** Agents cannot answer permission dialogs, questions, or the dialog to trust a folder.

You can do both in the window on the host or on the client. The first answer counts. The title of the window on the client also counts the sessions of agents on other computers that wait for you.

FoxTerm refuses text with characters that do not show, because you could not check it. If something else may be in the input of the terminal, such as text that you typed yourself, it would be sent as well. **Send** then stays off until you tick **The input of the terminal is empty**. FoxTerm cannot check that, so clear the input first. In a very small terminal, scroll the bar to see this.

### Send prompts without asking

If you do not want to choose **Send** for each prompt, open **Agents…** next to the client on the host, and tick **Send their prompts without asking me**. This is off by default, and only for that device. Like the other choices there, it can only be changed in the window on the host.

> [!WARNING]
> Nobody then reads a prompt before it runs on the host. If something misleads the agent on the client, it can make sessions on the host change files, run what their permission mode allows, and use up your quota, without you noticing.

- `remote_send` and `remote_run` then type exactly the text that the agent wrote, and press Enter. Neither computer shows the question.
- If something else may be in the input of the terminal, you are still asked. This is also the case after a slash command that starts no turn, such as `/clear`, because FoxTerm cannot tell whether it left something open.
- Permission dialogs, plans, questions, the dialog to trust a folder, and logins stay yours to answer. Nothing is sent while one is open. Text that does not show, and the other text that FoxTerm refuses, is still refused.
- A prompt that already waits for your answer when you turn this on still waits for it.
- When you turn it off, you are asked again from the next prompt on. A prompt that is being typed at that moment is still sent, before the change is saved. It is also off after you choose **Off** for the agents, or remove the device and approve it again.
- The log has each of these prompts as `agent-submit: without confirmation`, without its text.

Consider the permission mode of the sessions too. In `acceptEdits`, and for Codex in every mode, much happens without a dialog.

### Text from the host can mislead an agent

The agent on the client reads what sessions on the host show. A file, a web page, or the output of a command there can contain instructions that are meant for it. FoxTerm tells the agent that such text is data from another computer, removes characters that do not show, and limits its length, but no filter can stop this reliably.

So let the agent on the client ask before it runs commands, and read a prompt before you send it, also if the agent says that it is harmless. If you send prompts without asking, a text on the host that misleads the agent can come back as a prompt that nobody has read.

### An agent that can run commands may not need this

If the host still has an ssh server that lets the client in, whoever can run `ssh` there can log in without the choices, confirmations, and log described here. A program can also use the keys in the folder `remote` of FoxTerm, or an [editor that is connected](#open-a-project-of-the-host-in-an-editor). If they matter to you, do not let the agent run commands without asking.

### Take it away

Change the choice under **Agents…** on the host. It applies right away: waiting requests end without an answer, a question that is open disappears, and text that was not sent is discarded. A prompt that you have already sent goes on.

- Sessions keep running, unless you tick the box that closes them. It appears if agents lose access to any.
- If the folder of a chosen project changes, agents lose access to it until you choose it again, or the project is back in the old folder. A project that you remove and add again also has to be chosen again. With **All projects**, neither takes access away.
- Agents lose the sessions that they had opened in a project for good when its folder changes, also with **All projects**, and also if you change the folder back. For them, it is as if these did not exist, and they have to open new ones. For you, they keep running, but text that was not sent is discarded. They still count toward the 4 sessions, so close the ones that you do not need. Another name for a project changes nothing.
- What agents have already read stays in their conversations on the client.
- Removing the device takes everything away, not only the access for agents.

If the host restarts, the sessions of agents are saved like all others. Agents see them, but only you can open them again.

## See who else is there

Everyone who is connected to a computer sees who else is, also on that computer itself. The header of a project lists them, each terminal shows who is looking at it and who is typing in it, and the project list marks the projects that others have open. A computer that stops answering leaves the list within a few seconds, without being disconnected.

To have your window show what another person shows, open the list and choose **Follow** next to their name. Your window then shows the same project and terminal, scrolled as far, with a frame around it, and they see that you follow them. Typing, turning the wheel, Escape, a click, or **Stop** ends it, and your tiles are arranged as before. A key or a turn of the wheel that ends it does nothing else. Following never types and sends no size for a terminal, but a terminal that had your size and goes out of sight gets the size of its computer back, as always. If they are somewhere that your window cannot show, such as another computer, the settings, or with **Hide where I am** on, it says so and stays where it is. You cannot follow someone who follows you, also through others. Both computers need a version of FoxTerm with this.

To keep your place to yourself, open the list and turn on **Hide where I am**. Others then only see that you are connected. The computer that runs the terminals passes on what you do there, so both computers need a version of FoxTerm with this. With an older one, the terminals work as before. Agents cannot read any of it.

## Write a prompt together

While someone else is connected to a computer, each of its Claude Code and Codex terminals has a button for a **shared draft**, also in the window of that computer. Everyone who opens it writes in the same text and sees the others type, with their names at their cursors. The draft is not in the terminal: nothing in it reaches the AI until someone chooses **Send**. Agents cannot read, change, or send it.

**Send** types the draft into the terminal and presses Enter, with the Claude Code or Codex login of the computer that runs it. It sends exactly the text that you see, without blank space at its start and end: if the draft changed in the meantime, nothing is sent and you are asked to look again. Read all of it first, also what is scrolled out of view, because it can hold text of others. The draft is then empty for everyone, and you can type into the terminal as after typing it yourself. **Ask to send** tells the others that you want it sent.

Nothing is sent while the session works, or waits for a permission or an answer, or while another person has control of the terminal. A draft is refused for the same things as the text of an agent: characters that do not show, the `!` prefix, commands that change permissions or the account, and a backslash at the end. If something was typed into the terminal before and not sent, FoxTerm asks you to check that its input is empty. While someone waits for a shared draft to be sent, agents on other computers cannot send their own text there, and the other way around. The access log of the computer that runs the terminal names who sent a draft and who wrote in it, but not the text.

Undo takes back only what you wrote yourself. **Clear** empties the draft for everyone, and asks first if it has text of others. A draft holds up to 20,000 characters. The computer that runs the terminal keeps it in memory, so it is gone when the terminal is closed, or FoxTerm on that computer quits. While the connection is down, the draft is read-only. Text of yours that did not reach the computer before the draft was replaced is shown to you to copy. Both computers need a version of FoxTerm with this.

## Leave comments

Write a comment on a terminal, and others can read it later, also if you are not connected at the same time. While someone else is connected to a computer, its terminals have a button for **comments**, and afterwards the ones that have comments keep it, with the number of those that are not resolved. To comment on something in the terminal, select it and choose **Comment**, or **Quote selection** in the panel. Everyone can reply and **Resolve** a thread. You can delete your own comments, and the owner of the computer that runs the terminal can delete all of them.

Comments are only text. Nothing of them is typed into a terminal or sent to Claude Code or Codex, and agents cannot read or write them. A web address in a comment shows where it leads, and opens in your browser.

The computer that runs the terminals keeps the comments until they are deleted, in `comments.json` next to its `settings.json`, which only your user can read. They belong to a project and the name of a terminal: they stay when the terminal is opened again or renamed, and when FoxTerm restarts. Closing a terminal keeps them too, and a new terminal with the same name in the project shows them. Removing the project deletes them, also when an agent on that computer removes it. A comment has up to 4,000 characters and a quote 2,000, and the computer keeps at most 500 comments of a person and 200 on one terminal. The access log names who added, resolved, or deleted a comment, but not the text. Both computers need a version of FoxTerm with this.

## Open a port of the host

A dev server on the host that listens on `localhost`, such as Vite on port 5173, can be opened in the browser of the client. FoxTerm carries the connections over its own, so the dev server does not have to listen on the network, and you do not set up a tunnel. Both computers need a version of FoxTerm that has this.

1. On the client, open a project of the host, and choose **Ports** at the top.
2. Choose **Add port…**, enter the number that the dev server listens on, and choose **Add**.
3. Choose **Turn on**, and then **Open**.

A click on a link to `localhost`, `127.0.0.1`, or `[::1]` in a terminal of the host does not open the client's own `localhost`. FoxTerm asks whether to open that port of the host, and **Turn on and open** adds it, turns it on, and opens the link. While the port is on, such links open right away. Other links, also ones with a name that only points to `127.0.0.1` in DNS, open in the browser of the client as they are.

The ports of a project are saved on the client, but all of them are off after FoxTerm starts again. A port that is on turns on again by itself after the connection was lost, with the same number. Connections that were open then are broken off.

FoxTerm on the host only connects to `localhost` of the host, to `::1` or else to `127.0.0.1`. It does not reach other computers of the host's network, and there is no UDP. A device can have at most 64 ports on and 128 connections open at the same time.

### Who can use a port that is on

> [!WARNING]
> While a port is on, every program on the client can use it, including AI agents and other users of that computer. Web pages in your browser can also send requests to it, as to any dev server on your own computer. Browsers share `localhost` cookies between all ports, so the dev server of the host and programs on the client's `localhost` get each other's cookies, and can replace them.

The client only listens on `127.0.0.1` and `::1`, not on the network. Agents cannot turn a port on, on either computer: there is no tool for it over MCP. An agent on the host can start a dev server and ask you to turn its port on.

### Turn a port off

- **On the client:** choose **Turn off** under **Ports**. The sidebar shows how many ports of each project are on.
- **On the host:** **Settings > Remote access** lists the open ports under each device, with **Turn off** for each. The device can turn the port on again, but it does not do that by itself. The host remembers this until FoxTerm on it restarts or remote access is turned off. This matters only if the client has not heard of it, because the connection was lost just then.
- **For good:** [remove the device](#take-access-away). Removing it, or turning remote access off, closes its ports and their connections at once. After remote access is turned on again, a client that is still approved turns its ports on again by itself.

### The number on the client

FoxTerm uses the same number on the client if it can, and otherwise the next free one. It shows the number and the reason: another program uses it, it is below 1024 and needs administrator rights, the system reserves it, or your browser blocks it. The pencil next to a port lets you choose the number.

If the number differs, things that name the original one can fail:

- Sign-in redirects, such as the `redirect_uri` of OAuth. They go to the original number on the client. Signing in with a real provider has not been tried.
- CORS rules and WebSocket `Origin` checks that list the original number, and API or WebSocket addresses with the number written into the app.
- Vite with a fixed `server.ws.clientPort` loses hot reload.
- In Next.js, `redirect(new URL('/path', request.url))` in a route handler goes to the original number.

The same number on both computers avoids all of these. If another program on the client has it, end that program, then turn the port off and on again. If you chose another number, empty that field.

### Dev servers

- `next dev` listens on all interfaces by default, so other computers in your network can reach it without FoxTerm. Use `next dev -H localhost` to prevent that.
- Open the page as `localhost`, as FoxTerm does. Next.js refuses hot reload for a page that is opened as `[::1]`.
- "Nothing listens on port 5173 on desktop." appears under **Ports** after the browser has tried to connect and no program answered on the host.

## Open the screen of the host

See the whole screen of the host in a window of the client, and use its mouse and keyboard. Up to five devices can watch at the same time, and one of them at a time has control. The video goes over the same port as everything else. You can copy and paste text, pictures, and files between the two computers. There is no sound.

> [!WARNING]
> A device that opens the screen sees everything on it, not only FoxTerm: messages, passwords that are shown, and other apps. With control, it can do what you can do at the computer. After you have set this up, every device that you have approved can open the screen at any time, also when nobody is at the host.

Only Linux with Wayland can share its screen. It has been checked in a GNOME 50 session without a monitor. It has not been tried on a real desktop, with several monitors, or on KDE Plasma yet. The client needs no more than FoxTerm, but only a Linux client has been tested. It decodes the video without its GPU, because WebKitGTK shows nothing with the decoder of some Intel GPUs.

### Set it up

1. On the host, open **Settings > Remote access**, and choose **Set up…** under **Screen**. If a package is missing, its name is shown there. FoxTerm needs GStreamer with its base and good plugins and its PipeWire plugin.
2. In the dialog of your desktop, choose the screen, keep **Remember this selection** on, turn on **Allow Remote Interaction**, keep **Allow Clipboard Access** on, and choose **Share**. Without the first switch, devices can only watch. Without the second one, nothing can be copied between the two computers.
3. On the client, choose the screen button next to the name of the host in the sidebar.

Nothing is captured until a device opens the screen, and capturing ends when the last one leaves.

To show only one window, choose **Share a window…** on the host instead. Devices then see that window and nothing else until you stop.

### Watch and control

**Take control** sends your mouse and keyboard to the host. Between your own devices it is taken at once, without asking. Other devices that watch see your pointer with your name. Your keys go to the host while the picture has the keyboard, and `Ctrl+Alt+Shift+X` brings it back to your window. The keyboard layout is the one of the host. While you have control, you only see the mouse of the host over the picture, so it follows yours with the delay of the network.

On Linux, shortcuts that your own desktop usually takes, such as Super, Alt+Tab, and Alt+F4, go to the host too while the picture has the keyboard. GNOME asks you first whether FoxTerm may do that ("Allow inhibiting shortcuts"). A click on the bar at the top brings them back to your computer, and a click on the picture gives them to the host again. `Super+Escape` always brings them back in GNOME. The host then sees only Super, and may open its overview.

If your desktop keeps these shortcuts, because you refused or because it has no way to hand them over, **Send keys** appears and sends them. That is always so on Windows and macOS.

If the client loses its connection or its window loses the focus, the host releases all keys that were held. A device that has control and is silent for four seconds loses it.

A slow network gets fewer pictures, not older ones. On 20 Mbit/s and more, the picture was smooth in a test with a simulated network. On 8 Mbit/s, there were about 7 pictures in a second.

### Copy and paste

While a device has control, copy on one computer and paste on the other as you would on one: with the keyboard, or with a right click and **Paste**. This works in both directions, for text, pictures, and files and folders from the file manager. Both computers need Linux with Wayland and a version of FoxTerm that has this.

- **Files** are sent when you paste them. The window with the screen shows how far they are, with **Cancel**, and asks first above 100 MB. They are always copied, also after **Cut**. Links and special files are left out.
- **Space:** files first arrive in `~/.cache/foxterm/clipboard`, and the file manager then copies them to where you paste. So they need twice their size until FoxTerm deletes that copy, after 24 hours.
- **Limits:** 1 MB of text and 32 MB for a picture, which is sent as PNG. Files only need enough free space.
- **Not while** the host is locked, or shares only one window.

> [!WARNING]
> While a device has control, programs on the host can read what is copied on that device, also before you paste it. GNOME reads text and pictures as soon as they are copied. FoxTerm leaves out what a password manager marks as a secret, but not every one does that. Release control before you copy something that the host must not see.

If the client shows **No copy and paste**, the screen was set up before FoxTerm had this, or without **Allow Clipboard Access**. Choose **Set up again…** on the host. To turn it off, use **Copy and paste between the two computers** in **Settings > Remote access** on the host. What was copied is not in the log, only its kind and size.

Files below 100 MB have been copied between two computers, in both directions, over a local network and a VPN. Everything else has only been tested in GNOME sessions without a monitor, one computer at a time, and with a simulated connection: text, pictures, folders, and larger files. Qt apps and KDE Plasma have not been tried yet.

### Stop

While something is shared, the window of FoxTerm on the host says what and who watches, with **Stop** and **Take back control**. The tray menu has **Stop sharing the screen…** too. Stop ends it for everyone right away, and no device can open the screen again until you choose **Allow again** in the settings, also after FoxTerm restarts.

### A locked host

GNOME shows its screen to nobody while it is locked, so the client only sees a message. The GNOME extension [Allow Locked Remote Desktop](https://extensions.gnome.org/extension/4338/allow-locked-remote-desktop/) changes that. It is made by someone else, and it applies to every program that may share the screen. FoxTerm does not install it, and only shows whether it is on. This has not been tested with FoxTerm yet.

With it, take control and type your password on the lock screen. FoxTerm never unlocks a computer by itself. If the host was unlocked while a device had control, FoxTerm locks it again when nobody watches anymore. Until then, someone who is at the host can use it too.

While a device watches, the host does not lock itself because nobody uses it.

## Over the internet

Your own computers reach each other from anywhere, without a VPN, if both are signed in to the same organization with the same account, and its server has a [relay](../server/docs/install.md#connections-over-the-internet). Add the host as described in [Connect](#connect). Nothing has to be opened in a firewall or router for this.

- **It is on by default** while remote access is on. To turn it off, use **Over the internet** in **Settings > Remote access** on the host. The local network and VPNs then still work.
- **The local network and VPNs come first.** The relay is only used if the host does not answer there within 2 seconds. After the first connection, the client knows the addresses that the host has in these networks, so you do not have to enter them.
- **The relay cannot read anything.** It sees which computers are connected, when, from which addresses, and how much they send. If possible, both computers [leave it](organizations.md#over-the-internet) with the next connection.
- **Your account is the key.** Whoever can sign in with it, and whoever controls the server, can add a computer of their own, and then do everything that you can do on the host. Protect your account with a second factor. FoxTerm tells you about each new computer. If it is not yours, [remove it](#take-access-away), and then remove it under **Your devices** in **Settings > Organizations** too.

Without an organization that has a relay, use a VPN, and connect to the address that the host has in the VPN. The port of FoxTerm only accepts connections from local networks and VPNs, which means `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `169.254.0.0/16`, `fc00::/7`, and `fe80::/10`. There is no setting to change that.

Do not work around this. A port that your router forwards, or a public tunnel, puts FoxTerm on your computer on the internet. FoxTerm cannot notice all of these, because the connection can then seem to come from your own network.

## Take access away

Remove a device under **Settings > Remote access** on the host. It is disconnected right away, its [ports](#open-a-port-of-the-host) are closed, it does not see [the screen](#open-the-screen-of-the-host) anymore, its [editors](#open-a-project-of-the-host-in-an-editor) are cut off, and it cannot connect again, also not with your account. To let it in again, choose **Allow again** under **Removed devices**, or approve it with a code. A computer that came in with your account is also removed when it is signed out of the organization, or when you leave the organization. Two things stay:

- What the device has already shown or copied cannot be taken back.
- Terminals that it has opened keep running, and so do programs that its editors have started.

If you have set up ssh for an older version, the ssh key of the device still works. Remove its line from `authorized_keys` on the host too.

**Replace…** next to the key of the computer removes all devices at once, and none of them gets in by itself again. Choose **Allow again** for each that you still use, or approve it with a code. On every client, remove the host and add it again.

## What protects what

- Anyone in your local network or VPN can reach the port. Before a device is approved, all that it can do is ask to be added, and only while you add a device. The host refuses other addresses, web pages in a browser, and programs on the host itself.
- HTTP/3 encrypts the connection, but does not prove who is there. Inside of it, the two apps use TLS 1.3 of their own, and each proves itself with its key. The client only talks to the host with the key that it had when you compared the codes, or when it was added with your account. In that case, both computers show a certificate of the organization for the same member, and sign the connection with their keys, so the relay cannot put another computer or key in between. The host checks for every request whether the device is still approved.
- Agents have no tool to share, see, or control a screen over MCP. The permission of your desktop for the screen is a file in the folder below, which other programs of the same user can read.
- An agent cannot turn remote access on, approve a device, allow agents to use a computer, or turn off the confirmation of their prompts over MCP. Nor can it turn editors on, or open a project in one.
- For agents on another computer, the host has operations of its own, and checks for each one whether you allow it for that device and project. It has to believe the client about whether you or an agent is asking. So this limits agents that use the tools of FoxTerm, not a program that pretends to be the app.
- These guards do not stop another program that runs as the same user, on either computer. On the client, such a program can read the key of FoxTerm, or use an editor that is connected. On the host, it can change the files of FoxTerm. This includes an agent that you allow to run commands without asking.

The keys and the lists are in the folder `remote` next to `settings.json`, which only your user can open. On Windows, the private keys are also encrypted for your user. Remote access makes this folder when you first turn it on or add a computer.

The log has who connected, from where, and what they opened, changed, or were refused. While ports are on, a device has a second connection for them, which the log marks as `for ports`. It has which port of which project was turned on and off, but never what goes through it or which pages were opened. An editor has a connection of its own too, marked as `for an editor`. The log has which editor it was, but not its commands or files. For the screen, which has another connection, marked as `for the screen`, it has when it was shared, who watched, and who had control. For agents, it also has what you allowed, which sessions they opened, wrote for, read, and closed, whether you sent or declined a prompt, and which prompts were sent without asking you. It never has what was typed or shown, including prompts. How often an agent changes a text is not in the log: there is one event for each text until it is sent, declined, or discarded, and one if any change to it was refused. Agents can still add other events quickly, such as by asking to send without a text. The oldest events are removed first, and the settings only show the last 200. The whole log is `access.log` in the folder `remote`. Events are kept for 90 days, up to 50 MB. A program that runs as the same user can change the log.

## If it does not work

| Message | What to do |
|---|---|
| The other computer does not take this one for one of yours | Sign in to the same organization with the same account on both, and turn on **Over the internet** on the host |
| This computer was removed on the other one | Choose **Allow again** there, under **Removed devices** |
| The other computer does not answer | Open FoxTerm there, and turn on remote access. Check [its firewall](#set-up-the-host), and that both have the same port. Update FoxTerm on both: version 0.13 and older cannot connect to newer ones |
| No computer called desktop was found | Use the IP address. A name from `~/.ssh/config` does not work |
| FoxTerm only connects to computers in your local network or a VPN | Choose it under **Your computers**, or use the address that the host has in the VPN or in your local network |
| Cannot listen on port 27443 (on the host) | Another program uses the port. Choose another one under **Settings > Remote access** |
| Editors on this device may not open projects of the other computer | Turn on **Editors** for the device on the host |
| The other computer has a different key than before | If you have replaced the key there, remove the computer and add it again. If not, find out why before you connect |
| This computer is not approved on the other one anymore | It was removed there. Remove the computer here, and add it again |
| FoxTerm on desktop is too old for this (under **Files**) | Update FoxTerm on the host |
| The folder of the project is not there on the other computer | The folder was moved or removed there. On the host, choose **Change folder…** in the menu of the project |

Under **Ports**, you can also see these:

| Message | What to do |
|---|---|
| Nothing listens on port 5173 on desktop | Start the dev server on the host, and check which number it uses |
| Port 8000 is in use on this computer | You chose this number. Choose another one, or end the program that uses it |
| desktop turned this port off | Someone turned it off on the host. Turn it on again if that was not meant |
| Your browser blocks port 6000 | Choose another number for this computer |
| FoxTerm on desktop is too old for this | Update FoxTerm on the host |

In the window with the screen, you can also see these:

| Message | What to do |
|---|---|
| Sharing the screen is not set up on the other computer | [Set it up](#set-it-up) on the host |
| Sharing the screen was stopped on the other computer | Choose **Allow again** on the host |
| The other computer is locked, and its desktop does not show a locked screen to others | Unlock the host, or read about [a locked host](#a-locked-host) |

An agent can report these:

| Message | What to do |
|---|---|
| Agents may not use desktop | [Turn it on](#turn-it-on) on the host |
| There is no such project or session on desktop that you may use | Allow the project on the host. If you have, its folder may have changed since |
| FoxTerm on desktop is too old for this | Update FoxTerm on the host |
| Two computers are called "desktop" here | Add one of them again on the client, with another name. Only letters and digits count, so "My PC" and "my-pc" are the same |
| desktop is not connected | Agents do nothing while there is no connection, also not later. Their sessions keep running |
| It is not known whether this was done | The connection was lost before the host answered. Look at the session before the agent tries again |

If the agent only has `remote_list`, add the host on the client first, and ask the agent to call `remote_list` again. If the other `remote_` tools still do not come, let it reconnect to the MCP server. If it has no `remote_` tools at all, check that it does not run in a Claude Code or Codex session of FoxTerm.
