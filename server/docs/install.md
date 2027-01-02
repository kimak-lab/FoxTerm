# Install FoxTerm Server

> Nobody from outside has reviewed its security yet. If you can, keep it in your own network or VPN.

To use FoxTerm alone on one computer, go to [Only for this computer](#only-for-this-computer). The rest is for a server that several computers use.

You need a computer that runs Linux with [Docker](https://docs.docker.com/engine/install/) and its Compose plugin, a name for it such as `foxterm.example.com`, and a login provider that everybody has an account at. The server runs PostgreSQL next to it, with people, computers, organizations with their groups, invitations, a log, the [wiki](../../docs/wiki.md) of each organization, and the [bots](../../README.md#bots-on-all-your-computers) of the people who want that. That is little, unless a wiki is large or many people use bots.

**You can read the wikis, the boards, and the chats with bots**, because they are not encrypted for whoever runs the server. Tell the people who use them. The chats can have code and passwords in them. The wikis and the boards are also what nobody can type in again after the database is lost, so [make backups](#backups).

It must be reachable by the people who use it, on port 443 for **TCP and UDP**. That can be the internet, or only your network or VPN. FoxTerm uses HTTP/3, which is UDP, and changes to HTTPS where UDP is blocked.

## Set up the login provider

People sign in with a provider that you have already. Make an application for a website there (a confidential client), and allow this address to come back to:

```
https://foxterm.example.com/callback
```

| Provider | Address of the provider | Notes |
|---|---|---|
| Google | `https://accounts.google.com` | In the [Google Cloud console](https://console.cloud.google.com/apis/credentials), make an OAuth client ID of the type web application |
| Microsoft Entra ID | `https://login.microsoftonline.com/TENANT/v2.0` | It does not tell whether an email address is confirmed, so an Owner or Admin has to let in each person who was invited |
| Keycloak, Authentik, Dex, and others with OpenID Connect | The issuer, as it is in `/.well-known/openid-configuration` | |
| GitHub | None | Make an [OAuth app](https://github.com/settings/developers). See below |

A server has one provider. It has to give the email address of who signs in. Only who has been invited by that address can sign in, besides members, who the directory of a company knows, and whoever runs the server. Until there is an operator, everybody with an account at the provider can.

## Start it

```bash
git clone https://github.com/kimak-lab/FoxTerm
cd FoxTerm
docker build -f server/Dockerfile -t foxterm-server .
cd server/deploy
./setup.sh
docker compose up -d
docker compose run --rm api doctor
```

`setup.sh` asks for the address and the provider, and writes `.env` with passwords that it makes. `doctor` checks the settings, the database, the provider, the clock, and whether the address leads to this server.

For **GitHub**, enter `github` as the address of the provider.

### Become the operator

The server writes a code to its log, which works once:

```bash
docker compose logs api | grep code=
```

In FoxTerm, choose **Sign in to a server**, and enter the address. Then enter the code and a name for your organization. You are its Owner, and FoxTerm opens.

If you are in an organization already, these are in **Settings > Organizations**. As the operator, you can make more organizations there, and invite the first Owner of each. You do not see who is in them.

Those who are invited need no link: they choose **Sign in to a server**, enter the address, and are in the organization after that.

## Only for this computer

A server that only you use needs no name, no certificate, and no open port. It still needs Docker and a login provider, because it has no passwords of its own. **Other computers cannot use it**, so you cannot share anything with somebody else. To change that later, install a server with a name, and make a new organization there.

1. At GitHub, make an [OAuth app](https://github.com/settings/developers) with the homepage `http://localhost:8080` and the callback `http://localhost:8080/callback`. Another provider works too, if it allows an address with `http://localhost`.
2. Get the files and the image, and answer the questions with `http://localhost:8080`, `github`, and the two values of the OAuth app:

   ```bash
   git clone https://github.com/kimak-lab/FoxTerm
   cd FoxTerm
   docker build -f server/Dockerfile -t foxterm-server .
   cd server/deploy
   ./setup.sh
   docker compose up -d
   docker compose logs api | grep code=
   ```

3. In FoxTerm, choose **Sign in to a server**, and enter `http://localhost:8080`, with `http://`. Then enter the code from the log and a name for your organization.

On Windows, run these commands in WSL with Docker Desktop. Nobody has tried that yet.

`setup.sh` opens the port only for this computer (`FOXTERM_PORT=127.0.0.1:8080`). Keep it so: the server has no HTTPS then. Docker starts the server again with the computer. While it does not run, FoxTerm works for [7 days](../../docs/organizations.md#foxterm-needs-an-organization).

## The certificate

FoxTerm only connects to a server whose certificate the computers trust.

- **Let's Encrypt** is what `setup.sh` chooses (`FOXTERM_TLS=auto`). It has to reach the server on TCP port 443 from the internet.
- **Your own certificate**, such as one of your organization: remove `FOXTERM_TLS` from `.env`, set `FOXTERM_TLS_CERT=/tls/cert.pem` and `FOXTERM_TLS_KEY=/tls/key.pem`, and add a file `compose.override.yaml`. The server runs as the user 65532, who has to be able to read the files. It notices when they are replaced.

  ```yaml
  services:
    api:
      volumes: ["./tls:/tls:ro"]
  ```

- **A reverse proxy** can end HTTPS, but then there is no HTTP/3, and most proxies cannot pass on what a later version needs to connect computers over the internet. So prefer to run without one. Otherwise remove `FOXTERM_TLS`, and set `FOXTERM_PROXIES` to the address of the proxy. The server then speaks plain HTTP on its port 443, which only the proxy may reach, and takes the address of the client only from it.

If something else has port 443 on this computer, set `FOXTERM_PORT` in `.env`, and add the port to `FOXTERM_URL`. Let's Encrypt still needs 443.

## Members from a directory

If your company has a directory such as Okta or Microsoft Entra ID, it can say who is a member, and remove whoever leaves: see [Members from the directory of your company](directory.md).

## Connections over the internet

Members can share projects with each other in one network or VPN without anything else. To let them connect from anywhere, also run the relay: a second program that copies data between two computers which cannot reach each other. It cannot read that data, because the computers encrypt it for each other.

1. In `.env`, remove the `#` in front of `FOXTERM_RELAY_URL` and `COMPOSE_PROFILES`. An older `.env` also needs `FOXTERM_RELAY_SECRET`: make one with `openssl rand -hex 32`.
2. Open port 8443 for TCP **and** UDP. Some networks only let people reach port 443: for them, give the relay a computer or an IP address of its own, and its own name.
3. Run `docker compose up -d`.

Each owner still has to turn on **Allow over the internet** in FoxTerm, and has to accept each new computer that comes this way. The relay also carries the connections between the computers of one person, if they turn that on.

| Setting | |
|---|---|
| `FOXTERM_RELAY_PORT` | The port on this computer, 8443 if not set. It must be the one in `FOXTERM_RELAY_URL` |
| `FOXTERM_RELAY_MBIT` | How much each organization may send, in Mbit/s. 50 if not set, and 0 for no limit |
| `FOXTERM_RELAY_MONTHLY_GB` | How much each organization may use in a month. Then the relay is off for it until the next month. No limit if not set |
| `FOXTERM_RELAY_SCREENS` | Set it to `off` to keep the screens of computers off the relay. `on` if not set |

You pay for the traffic: everything comes in once and goes out once. A terminal needs little. A screen needs up to 9 Mbit/s for each person who watches it, which is about 4 GB in and 4 GB out in an hour. It only costs that while the two computers cannot leave the relay, see below. Screens and terminals share `FOXTERM_RELAY_MBIT`, so raise it if several people of one organization watch screens at the same time.

Two computers whose routers allow it leave the relay after a moment and send to each other directly. For that, the relay tells each of them the address that it comes from, so it has to see the real one. It does not with rootless Docker, or behind something that passes on UDP with an address of its own. Then everything still works, but stays on the relay.

**On another computer**, run only `relay` there, with `FOXTERM_RELAY_URL`, the same `FOXTERM_RELAY_SECRET`, `FOXTERM_RELAY_API` with the address of your server, and `FOXTERM_TLS=auto`.

The relay ends a connection within a few seconds after somebody was removed. If it cannot ask the API for 30 seconds, it ends all of them.

### Behind Traefik

The relay cannot be behind a reverse proxy that ends HTTPS. With Traefik on the same computer, it can have a name and a certificate of its own, and Traefik passes on only the check of that certificate:

1. Make a second name for this computer, such as `relay.example.com`, and open port 8443 for TCP **and** UDP.
2. Put the service `relay` in the network of Traefik, which needs the entry point `websecure` on port 443 and its Docker provider.
3. Add to `.env`, and run `docker compose up -d`:

   ```
   FOXTERM_RELAY_URL=https://relay.example.com:8443
   COMPOSE_PROFILES=relay
   FOXTERM_RELAY_TLS=auto
   FOXTERM_RELAY_TRAEFIK=true
   FOXTERM_RELAY_HOST=relay.example.com
   ```

If Traefik gets certificates with the TLS challenge itself, turn on `allowACMEByPass` for the entry point `websecure`.

## Backups

There are three parts. Keep the third one away from the other two: with all of them, somebody could make certificates for your organizations.

```bash
umask 077 # only you can read the files
docker compose run --rm -T migrate backup > foxterm-database.backup
docker compose run --rm -T signer backup-keys > foxterm-keys.backup
```

1. The database, with names, email addresses, the log, all pages of the wikis with their history, the boards with their images, and the chats with bots. The server can run meanwhile. Make this one often, for example each night: what was written after it is lost.
2. The keys of the organizations, encrypted. They change only when an organization is made, or gets [a new key](#a-new-key-for-an-organization).
3. The file `.env`, or at least `FOXTERM_KEYS_SECRET` in it. Without it, nobody can open the keys again.

### Restore

On a new computer, with the same `compose.yaml` and `.env`, before the first start:

```bash
docker compose run --rm -T migrate restore < foxterm-database.backup
docker compose run --rm -T signer restore-keys < foxterm-keys.backup
docker compose up -d
```

`restore` only writes into an empty database. FoxTerm shows no difference if the address is the same: everybody stays signed in.

**Whoever was removed after the backup was made is back**, and so are devices that were signed out. So nobody can connect to a computer of somebody else until two people have looked:

1. An Owner of the organization opens **Settings > Organizations > Members**, removes who should not be there, and chooses **I have checked the list**.
2. You, who run the server, see the Owners of each restored organization in **Settings > Organizations**. If one of them was removed since the backup, ask another Owner to remove them, then choose **Look again**. If they are the right ones, choose **These are the right Owners**.

The second step is there because a removed Owner is an Owner again too, and could say alone that all is well. If you are also the only Owner, you do both.

**Pages of a wiki are as they were at the backup.** A computer that has newer ones says so in the wiki, and can export them.

**The boards are as they were at the backup too**, in the same way.

**Chats with bots come back by themselves** from the computers that have newer ones. A chat that was deleted after the backup can come back too.

Open invitations of organizations that have members do not come back. Send them again. The [directory of a company](directory.md#after-a-restore) needs a new token after both steps.

## The log of an organization

The server writes down what happens in each organization: who has made it, invited, joined, left, or was removed, which computers were added and signed out, and changes of roles, groups, the policy, and the key. The computers that share something also tell it who has connected to them and what they did there, such as asking for control of a terminal.

Each entry has the time, the result, and the name, email address, and computer of who has done it, as they were then. If it was on a shared computer, it also has the name of that computer, its owner, the ID of the project, and the role. What the directory of a company does is by "the directory". The log never has what is on a screen, what somebody has typed, the path of a folder, or an invitation link.

Owners and Admins of the organization see all of it. Members only see what they did, and what was about them or their computers. As the operator, you do not see it in FoxTerm, but it is in the database and in its backups.

What a shared computer tells is only as true as that computer: its owner can change it. It cannot write anything that looks as if it came from the server or from another computer.

Entries are removed after 90 days. Set `FOXTERM_LOG_DAYS` in `.env` to another number, or to 0 to keep them.

## The wikis

Each organization can use 500 MB for its [wiki](../../docs/wiki.md), with the history and the trash. Set `FOXTERM_WIKI_MB` in `.env` to another number. When it is full, nobody there can save a page until an Owner or Admin deletes something for good.

Pages in the trash are deleted for good after 30 days. As the operator, you do not see the wikis in FoxTerm, but they are in the database and in its backups.

## The boards

Each organization can use 1 GB for its [boards](../../docs/board.md), with the comments, the images, the history, and the trash. Set `FOXTERM_BOARD_MB` in `.env` to another number. When they are full, nobody there can add anything until an Owner or Admin deletes something for good.

Images are in the database, so its backups can become much larger than before: up to 1 GB for each organization. Keep enough space for them.

Issues in the trash are deleted for good after 30 days, and images that were sent but never used after a day. As the operator, you do not see the boards in FoxTerm, but they are in the database and in its backups.

## The bots

Each person can keep 200 MB of [bots and chats](../../README.md#bots-on-all-your-computers) here. Set `FOXTERM_BOTS_MB` in `.env` to another number. When it is full, new chats stay on the computer that they are on, until the person deletes some.

What belongs to somebody who is in no organization anymore is deleted after 30 days. Nobody else sees the chats in FoxTerm, and neither do you, but they are in the database and in its backups.

## A new key for an organization

The server signs with this key who is a member, and the computers of the members check that. Give an organization a new one

- if somebody else may have the old one: they have `FOXTERM_KEYS_SECRET` and a backup of the keys, or were on the computer of the server,
- or from time to time, if your rules ask for it.

FoxTerm shows the ID of each organization to whoever runs the server, in Settings > Organizations.

```bash
cd server/deploy
./new-key.sh ID          # the old key vouches for the new one: nobody has to do anything
./new-key.sh ID leaked   # somebody else may have the old key: everybody has to accept the new one
```

The server is off for a few seconds. Nobody is signed out, and what is shared stays shared.

After `leaked`, no computer lets anybody in, or connects to another one, until its user accepts the new key in Settings > Organizations. An Owner accepts it first, after comparing it with you, and then tells the others the key over a phone call or in person. Do not send it through what may have been broken into.

**A computer that cannot reach the server keeps trusting the old key.** So after a leak, ask everybody who shares something to open FoxTerm with a connection to the server, or to turn off remote access until then. If the secret itself was seen by others, make a new server with another `FOXTERM_KEYS_SECRET`, because old backups still open with the old one.

Make a new backup of the keys afterwards.

## Use the image from GitHub

Instead of building the server, you can download it, for amd64 and arm64. Add one line to `.env`:

```bash
FOXTERM_IMAGE=ghcr.io/kimak-lab/foxterm-server:latest
```

| Tag | |
|---|---|
| `latest` | The newest release |
| `1.2.3` | One release. Use this to decide yourself when to change the version |
| `edge` | Made from `main` now and then, to try what is not released |

GitHub signs each image as made by our workflow from the code in this repository. To check that with the [GitHub CLI](https://cli.github.com):

```bash
gh attestation verify oci://ghcr.io/kimak-lab/foxterm-server:latest --repo kimak-lab/FoxTerm
```

## Update

[Make a backup](#backups) first. The database is changed as needed, and an older version may not work with it afterwards.

Update the server before the apps: an app that is newer than the server has no wiki or boards until then, or keeps its bots only on the computer.

With the image from GitHub:

```bash
cd server/deploy
git pull # compose.yaml can change too
docker compose pull
docker compose up -d
```

If you build it yourself:

```bash
git pull
docker build -f server/Dockerfile -t foxterm-server .
cd server/deploy && docker compose up -d
```

## If you change the server

The server is under the [GNU AGPL 3.0](../LICENSE). If people use a changed version over a network, you have to offer them its code. Set `FOXTERM_SOURCE_URL` to where that is. The pages of the server and FoxTerm then link to it.

## Settings

| Variable | Meaning |
|---|---|
| `FOXTERM_URL` | The address of the server, without a path |
| `FOXTERM_TLS` | `auto` for Let's Encrypt |
| `FOXTERM_TLS_CERT`, `FOXTERM_TLS_KEY` | Files with a certificate and its key |
| `FOXTERM_PROXIES` | Addresses or networks of a reverse proxy, separated by commas |
| `FOXTERM_OIDC_ISSUER`, `FOXTERM_OIDC_CLIENT_ID`, `FOXTERM_OIDC_CLIENT_SECRET` | The login provider |
| `FOXTERM_GITHUB_CLIENT_ID`, `FOXTERM_GITHUB_CLIENT_SECRET` | GitHub instead |
| `FOXTERM_LOG_DAYS` | How many days the log of an organization is kept. 90 if not set, and 0 to keep all of it |
| `FOXTERM_WIKI_MB` | How much the wiki of each organization can use, in MB. 500 if not set |
| `FOXTERM_BOARD_MB` | How much the boards of each organization can use, with their images, in MB. 1000 if not set |
| `FOXTERM_BOTS_MB` | How much the bots and chats of each person can use, in MB. 200 if not set |
| `FOXTERM_SOURCE_URL` | Where the code of this version is |
| `FOXTERM_KEYS_SECRET` | What the keys of the organizations are encrypted with |
| `FOXTERM_DATABASE`, `FOXTERM_DATABASE_OWNER` | PostgreSQL for the API, and for whoever has the tables |

Each one with a secret can also be a file: add `_FILE` to its name, such as `FOXTERM_KEYS_SECRET_FILE`. Without Docker, there are also `FOXTERM_LISTEN`, `FOXTERM_SIGNER`, `FOXTERM_KEYS`, `FOXTERM_TLS_DIR`, and `FOXTERM_ACME_DIRECTORY`.
