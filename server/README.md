# FoxTerm Server

> Its security was not reviewed by anybody else yet, and anything can still change. If you can, keep it in your own network or VPN.

The server that you run yourself, so that the people of an organization know each other's computers in [FoxTerm](../README.md). It says who somebody is and which computers are theirs. What they may do on a computer is only decided there, by its owner. It never sees what is in a terminal. It also has the [wiki](../docs/wiki.md) of each organization, which whoever runs it can read.

FoxTerm [needs a server](../docs/organizations.md#foxterm-needs-an-organization) from version 0.15, and does not contact one until you sign in. No address is built in.

[How to install it](docs/install.md), and how [members come from the directory of a company](docs/directory.md)

## Parts

| Folder | What it does |
|---|---|
| `cmd/foxterm-server` | The program with all commands |
| `internal/httpapi`, `internal/orgs` | What FoxTerm asks for, and who may do it |
| `internal/scim` | What the directory of a company, such as Okta, can call to say who is a member |
| `internal/login` | Signing in with a provider, and the few pages for the browser |
| `internal/store` | PostgreSQL. Its row-level security keeps organizations apart even if a check above it is missing |
| `internal/relay` | A process of its own that connects computers over the internet. It has neither the database nor keys, and cannot read what it copies |
| `internal/signer` | A process of its own with the keys of the organizations, which the API cannot read |
| `internal/web` | HTTP/3 and HTTPS on one port |
| `internal/doctor` | Checks an installation |
| `deploy` | Docker Compose |

## Test

```bash
go test -race ./...
```

The tests start PostgreSQL in a container of their own. To use another one, set `FOXTERM_TEST_DATABASE`.

## License

Unlike the app, the code in this folder is under the [GNU Affero General Public License 3.0](LICENSE). If you run it as it is, you do not have to do anything. If you change it and others use your server over a network, you have to offer them the code of your version: set `FOXTERM_SOURCE_URL` to where it is, and the pages of the server and FoxTerm show it.

The folder [`protocol`](../protocol) is under the Apache License 2.0. Code from this folder must not be copied into it or into the app.
