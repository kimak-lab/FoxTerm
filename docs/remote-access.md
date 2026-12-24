# Remote access

Use the terminals of one of your computers from another one. In this guide, the **host** is the computer that runs the terminals, and the **client** is the one you sit at. Both need FoxTerm.

FoxTerm opens no network port. The client runs the `ssh` of its system, which starts `foxterm connect` on the host, and that connects to the FoxTerm app that is already open there. The terminals keep running on the host when the client disconnects.

> [!WARNING]
> A client that you approve can do everything that you can do in FoxTerm on the host: type, answer permission dialogs, and open shells. Only approve your own computers.

> [!NOTE]
> Remote access is new. It was tested between two apps on one Linux computer. It has not been tested on Windows yet, neither as the host nor as the client, and not over a VPN.

## Requirements

- FoxTerm on both computers, in versions that work together. If they do not, the app says which one to update.
- An ssh server on the host, and an ssh client on the client.
- Both computers in the same local network or in the same VPN, such as Tailscale, NetBird, or WireGuard.
- FoxTerm must be open on the host. The host must be logged in to the desktop, and must not go to sleep. A locked screen is fine.

## Set up the host

### Linux

Install the ssh server of your distribution. On Debian or Ubuntu:

```bash
sudo apt install openssh-server
```

### Windows

In PowerShell, run as administrator:

```powershell
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
Start-Service sshd
Set-Service -Name sshd -StartupType 'Automatic'
```

This also creates the firewall rule `OpenSSH-Server-In-TCP`, which opens port 22. Limit it to your local network, and to your VPN if you use one. This example has the addresses of Tailscale and NetBird:

```powershell
Set-NetFirewallRule -Name OpenSSH-Server-In-TCP -RemoteAddress LocalSubnet,100.64.0.0/10
```

### Log in with a key

FoxTerm cannot answer the questions of ssh, so logging in must work without a password. Make a key on the client if you have none, with `ssh-keygen -t ed25519`. Then add the line in its `.pub` file to this file on the host:

| Host | File |
|---|---|
| Linux | `~/.ssh/authorized_keys`. From a Linux client, `ssh-copy-id name@host` does this |
| Windows, standard user | `C:\Users\<name>\.ssh\authorized_keys` |
| Windows, administrator | `C:\ProgramData\ssh\administrators_authorized_keys` |

Only administrators and the system may have access to the last one. In PowerShell, run as administrator:

```powershell
icacls.exe "C:\ProgramData\ssh\administrators_authorized_keys" /inheritance:r /grant "Administrators:F" /grant "SYSTEM:F"
```

Now run `ssh name@host` once in a terminal on the client. ssh asks whether it is the right computer. Compare the fingerprint with the one that this prints on the host:

```bash
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub
```

On Windows, the file is `C:\ProgramData\ssh\ssh_host_ed25519_key.pub`. If your key has a passphrase, add the key to the ssh agent, because FoxTerm cannot ask for it.

## Connect

1. On the host, open **Settings > Remote access**, and turn on **Let your other computers connect**.
2. Choose **Add a device**. The host now waits for 10 minutes.
3. On the client, choose **Add computer** at the bottom of the sidebar, and enter the address as for ssh, such as `name@host`.
4. Both computers show a code. Approve the client on the host, but only if the codes are the same.

The projects of the host now appear in the sidebar of the client, below its own. The client connects by itself from then on, also after an outage.

- Everything that you do with a terminal of another computer says so, for example "Close terminal api on desktop?".
- Whoever types in a terminal decides on its size. In the window of the other computer, a button in the title of the terminal fits it to that window again.
- While there is no connection, nothing of what you type is sent, also not later. The host refuses what has been on its way for more than 5 seconds.
- Agents on the client cannot see or control the terminals of the host.
- While remote access is on, closing the window on the host only hides it. Quitting the app or updating it stops the terminals.

## Over the internet

Use a VPN, and connect to the address that the host has in the VPN. FoxTerm refuses every other address: it only accepts connections from local networks and VPNs, which means `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `169.254.0.0/16`, `fc00::/7`, and `fe80::/10`. There is no setting to change that.

Do not work around this. A port that your router forwards, a jump host, or a public tunnel puts the ssh server of your computer on the internet. FoxTerm cannot notice all of these, because the connection can then seem to come from your own network.

## Take access away

Remove a device under **Settings > Remote access** on the host. It is disconnected right away, and cannot connect again without a new approval. Three things stay:

- What the device has already shown or copied cannot be taken back.
- Its ssh key still works. Remove its line from the `authorized_keys` file too. Someone who has that key can log in to the host and do much more than FoxTerm allows.
- Terminals that it has opened keep running.

If a computer is lost, do both. **Replace…** next to the key of the computer removes all devices at once. Every client must then remove the host and add it again.

## What protects what

- ssh decides who can log in to the host, and proves the host to the client. FoxTerm never turns off the check of the host key.
- Inside of that connection, the two apps use TLS 1.3, and each proves itself with a key of its own. The host checks for every request whether the device is still approved.
- An agent cannot turn remote access on or approve a device over MCP. `foxterm connect` also refuses to work inside a session.
- These guards do not stop another program that runs as the same user, on either computer. On the client, such a program can use your ssh key and read the key of FoxTerm. On the host, it can change the files of FoxTerm. This includes an agent that you allow to run commands without asking.

The keys and the lists are in the folder `remote` next to `settings.json`, which only your user can open. On Windows, the private keys are also encrypted for your user. Remote access makes this folder when you first turn it on or add a computer.

The log has who connected, from where, and what they opened, changed, or were refused. It never has what was typed or shown. Events are kept for 90 days, up to 50 MB. A program that runs as the same user can change the log.

## If it does not work

| Message | What to do |
|---|---|
| Permission denied, or Host key verification failed | Run `ssh name@host` in a terminal, as described in [Log in with a key](#log-in-with-a-key) |
| FoxTerm is not running on the other computer | Open it there, in the desktop of the same user |
| Remote access is off on the other computer | Turn it on there |
| The other computer only accepts connections from its local network or a VPN | Use the address that the host has in the VPN or in your local network |
| FoxTerm was not found on the other computer | FoxTerm is installed in another folder. Enter the full path as the command, such as `/opt/foxterm connect` |
| The other computer has a different key than before | If you have replaced the key there, remove the computer and add it again. If not, find out why before you connect |
| This computer is not approved on the other one anymore | It was removed there. Remove the computer here, and add it again |
