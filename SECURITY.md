# Security policy

## Supported versions

Security fixes are only made for the [latest release](https://github.com/kimak-lab/FoxTerm/releases/latest). Update before you report a problem, if you can.

## Reporting a problem

Do not open a public issue. [Report it privately on GitHub](https://github.com/kimak-lab/FoxTerm/security/advisories/new) instead, and include:

- the version of FoxTerm, from **Settings > Updates**, and your Linux distribution
- what an attacker could do, and what they need for it
- the steps to reproduce it

Please give us time to publish a fix before you make the problem public.

## Scope

Examples of problems we want to hear about:

- installing an update or a release whose signature or checksum is not valid
- another user on the same computer reaching the control socket or reading saved data
- terminal output or a web link that makes the app run something
- an MCP tool that answers a permission dialog, or gets around the input guards

The guards on MCP input prevent accidents. They are not a boundary against other processes of the same user, which can already do anything that user can. A report that needs such a process is still useful, but we treat it as a normal bug.

Report problems in Claude Code or Codex themselves to Anthropic or OpenAI.
