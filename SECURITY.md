# Security policy

## Supported versions

This is also for FoxTerm Server, whose security was not reviewed by anybody else yet.

Security fixes are only made for the [latest release](https://github.com/kimak-lab/FoxTerm/releases/latest). Update before you report a problem, if you can.

## Reporting a problem

Do not open a public issue. [Report it privately on GitHub](https://github.com/kimak-lab/FoxTerm/security/advisories/new) instead, and include:

- the version of FoxTerm, from **Settings > Updates**, and your operating system
- what an attacker could do, and what they need for it
- the steps to reproduce it

Please give us time to publish a fix before you make the problem public.

## Scope

Examples of problems we want to hear about:

- installing an update or a release whose signature or checksum is not valid
- another user on the same computer reaching the control socket or reading saved data
- terminal output or a web link that makes the app run something
- another computer using remote access without the approval of the user, after its approval was taken away, or while remote access is off
- anything that a computer in the same network can do on the port of remote access before it is approved, besides asking to be added while the user adds a device
- an editor that is let in to another computer without a click or an answer of the user, although no editor was connected, or after **Stop**
- a screen that is shared without the permission of the user, that a device still sees after **Stop** or after its approval was taken away, or input from a device that does not have control
- a member of an organization who sees the [screen](docs/organizations.md#share-your-screen) without a grant for it, after it has ended, who can only watch and sees it while the owner does not share it, or from a computer that the owner has not let in, who does anything on a locked screen, or who gets something from the clipboard
- an agent that turns remote access on, shares or controls a screen with the tools of FoxTerm, approves a device, allows agents to use a computer, or turns off the confirmation of their prompts over MCP
- an agent on another computer that uses the tools of FoxTerm to reach a project that the user does not allow, or a session that was not opened by agents on that computer
- a text of such an agent that is sent without the confirmation of the user, although the user did not turn that off for the computer, or that is not the text that the user was shown
- text of a session on another computer that gets out of the markers in the result of a tool. Names and the short reason of a refusal are outside of them on purpose
- a member of an organization who sees something that was not [shared with them](docs/organizations.md), can do more than [their role](docs/organizations.md#share-a-project) allows, gets full access from a computer that the owner has not let in, or still has access after it was taken away, has ended, or after the computer has heard that they were removed
- a server or policy of an organization that gets a computer to share more than its user has chosen, or that learns what is in a terminal
- a relay that reads or changes what it carries, or a computer that connects over the internet, with or without the relay, without the approval of the owner, except the [own computers of the owner](docs/organizations.md#your-own-computers)
- a computer that gets in as [one of the owner](docs/organizations.md#your-own-computers) over the internet without being in their list, that is added that way without a valid certificate for the same member, or that gets in by itself again after it was removed. That whoever has the account of the owner, or controls the server that makes the certificates, can add a computer is known
- on a [FoxTerm Server](server/README.md): somebody who sees or changes an organization that they are not in, signs in as somebody else, or gets the key of an organization
- a page of a [wiki](docs/wiki.md) that makes the app run something, loads something from elsewhere, or opens an address without a click; or somebody who reads or changes the wiki of an organization that they are not in, or still gets pages after they were removed. That whoever runs the server can read it is known
- somebody else than their user who sees or changes the [bots and chats](README.md#bots-on-all-your-computers) that a server has, a chat that gets to a server although the user has not agreed to that, or something from a server that makes a bot start by itself. That whoever runs the server can read them, and can change what a bot is told, is known
- an agent that changes a wiki without the user agreeing to exactly what is saved, that gets the wiki of another organization than that of its project with the tools of FoxTerm, or that uses them although the policy of the organization does not allow it
- an agent, another computer, or a guest that sees or uses a terminal while FoxTerm [is locked](docs/organizations.md#foxterm-needs-an-organization), or that unlocks it. That the user of the computer can get around the lock is known: they have the files, the clock, and the code
- a [company directory](server/docs/directory.md) that makes an Admin or Owner, removes an Owner, or reaches another organization, or somebody whom it has turned off and who still has access after the computer has heard of it
- an agent that signs in to a server, shares a project, or uses one that others share
- an MCP tool that answers a permission dialog, or gets around the input guards

The guards on MCP input prevent accidents. They are not a boundary against other processes of the same user, which can already do anything that user can. A report that needs such a process is still useful, but we treat it as a normal bug.

The same is true for remote access: a program that runs as the same user can read its keys, change its files, and use an editor that is connected to another computer. [The guide](docs/remote-access.md#what-protects-what) says what protects what.

What agents on another computer may use is not a sandbox, and does not stop an agent that can run commands: it can use an ssh server on the other computer, or make a connected editor do something. FoxTerm warns about that before editors are turned on. We also know that text from a session can mislead the agent that reads it. That is not a problem in FoxTerm by itself, but tell us about ways to make the markers fail.

Report problems in Claude Code or Codex themselves to Anthropic or OpenAI.
