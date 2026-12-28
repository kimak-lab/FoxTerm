# Security policy

## Supported versions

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
- an agent that turns remote access on, shares or controls a screen with the tools of FoxTerm, approves a device, allows agents to use a computer, or turns off the confirmation of their prompts over MCP
- an agent on another computer that uses the tools of FoxTerm to reach a project that the user does not allow, or a session that was not opened by agents on that computer
- a text of such an agent that is sent without the confirmation of the user, although the user did not turn that off for the computer, or that is not the text that the user was shown
- text of a session on another computer that gets out of the markers in the result of a tool. Names and the short reason of a refusal are outside of them on purpose
- an MCP tool that answers a permission dialog, or gets around the input guards

The guards on MCP input prevent accidents. They are not a boundary against other processes of the same user, which can already do anything that user can. A report that needs such a process is still useful, but we treat it as a normal bug.

The same is true for remote access: a program that runs as the same user can read its keys, change its files, and use an editor that is connected to another computer. [The guide](docs/remote-access.md#what-protects-what) says what protects what.

What agents on another computer may use is not a sandbox, and does not stop an agent that can run commands: it can use an ssh server on the other computer, or make a connected editor do something. FoxTerm warns about that before editors are turned on. We also know that text from a session can mislead the agent that reads it. That is not a problem in FoxTerm by itself, but tell us about ways to make the markers fail.

Report problems in Claude Code or Codex themselves to Anthropic or OpenAI.
