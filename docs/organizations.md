# Share projects with your organization

Let people of your organization watch the terminals of a project on your computer, write prompts with you, or work in them, while the project stays where it is. You choose each project, each person, and what they can do, on the computer that has the project.

> [!WARNING]
> **The security of sharing was not reviewed yet by anybody else.** It has run between containers on one Linux computer, not between two computers, and not on Windows or macOS. Nothing is shared until you choose it.

## FoxTerm needs an organization

From version 0.15, FoxTerm is locked until you are in an organization. One is enough, also if you are its only member. Before you update from an older version, [install a server](../server/docs/install.md), or ask for an invitation to one.

- **While FoxTerm is locked,** the window only shows how to sign in or join. Agents get an error, your other computers and your colleagues cannot connect, and you do not get notifications of terminals. You can still update FoxTerm.
- **Programs keep running.** If FoxTerm locks while you work, for example because you were removed, the programs in your terminals do not notice it. You see them again after you join an organization. Your projects are never deleted. To end the programs, select **Stop all terminals and quit**.
- **If the server does not answer,** FoxTerm keeps working for 7 days after its last answer, also after a restart. After a few minutes, the window says how much time is left. When the server answers again, all is as before.
- **Agents cannot unlock it.** They have no tool to sign in or to join.

This is a rule for how FoxTerm is used. It does not protect the files on your computer, and does not stop somebody who changes the code of FoxTerm or the clock of their computer.

## What you need

- A [FoxTerm Server](../server/docs/install.md) that your organization runs. It says who is a member, and has the [wiki](wiki.md) and the [boards](board.md) of the organization and, if you want, [your bots](../README.md#bots-on-all-your-computers). It never sees what is in a terminal, and cannot give anybody access to your computer.
- All computers in the same local network or VPN. To connect from anywhere else, see [Over the internet](#over-the-internet).
- On the computer that shares: [remote access](remote-access.md#set-up-the-host) turned on, and its port open in the firewall. This does not let your colleagues use your computer like your own devices do.

## Sign in and join

These buttons are on the first page of FoxTerm, as long as you are in no organization.

Only who has been invited can sign in to a server: an Owner or Admin enters your email address, and you sign in with the account that has it.

1. Open **Settings > Organizations**, select **Sign in to a server**, and enter the address of the server.
2. Your browser opens to sign in. Check that the page has the name of your computer before you continue. You are in the organization after that.

If somebody has sent you an invitation link, you can select **Join with an invitation** and paste it instead. You need the link if you are signed in to the server already, or else sign out and in again. An invitation works for 7 days. If the login provider does not confirm your email address, an Owner or Admin lets you in.

You can be signed in to several servers, and be in several organizations.

The page shows the key of each organization, in its **More** tab. Compare it once with an Owner, over a phone call or in person, if you want to be sure that nobody is between you and the server.

## Work in one organization at a time

If you are in several organizations, choose one at the top of the sidebar. The window then shows only its projects, and the computers of its members. An agent can choose it too, over MCP, if you ask it to.

- **Nothing stops.** Terminals and agents in the other projects keep running. You still get their notifications, with the name of the organization, and the top of the sidebar says how many terminals need you elsewhere. Selecting a notification goes there.
- **Each project belongs to one organization.** A new project belongs to the one that you look at. To change it, open the menu of the project, and select **Organization**. An agent has to say which one a new project belongs to, and cannot move it after that. Projects that you made before you joined a second organization, and projects that agents created in FoxTerm 0.19.0 and earlier, belong to the first one that you joined on this computer. Your own other computers are always shown.
- **You can only share a project with the organization that it belongs to.** If you move a project, whoever it is shared with loses it at once. FoxTerm asks you first.
- **To move several projects at once**, select **Move projects…** in the organization list at the top of the sidebar, or under **Organization** in the menu of a project. Choose the organization and the projects.
- If you leave an organization, or sign out of its server, its projects stay on this computer, and belong to none. The copy of its [wiki](wiki.md) and its [boards](board.md) is deleted, with what you have written there and not saved.
- When you sign out of the server that has [your bots](../README.md#bots-on-all-your-computers), FoxTerm asks whether to delete their chats on this computer. If somebody signs this computer out from elsewhere, they are deleted. What the server does not have yet always stays. The server deletes your bots 30 days after you have left the last organization on it.

This only changes what you see. It does not keep the projects apart: agents can still see all of them, and which organization each belongs to. If the work of two customers must be separate, use another user account of the computer for each. The server does not learn which projects belong to an organization, only which ones you share.

## Share a project

1. Open the menu of the project, and select **Share…**.
2. Choose a person or a [group](#groups), what they can do, and for how long. It ends by itself then, after 30 days unless you choose something else, or 7 for full access.

| They can | Watch | Propose | Full access |
|---|:---:|:---:|:---:|
| See the names of the project and its terminals, and whether an AI CLI is working | ✓ | ✓ | ✓ |
| See the screen of each terminal from when they open it, also in terminals that you open later | ✓ | ✓ | ✓ |
| Write in the shared draft of an AI session, and ask you to send it | | ✓ | ✓ |
| Send a shared draft, type in the terminals, answer agents, and open and close terminals | | | ✓ |

With none of these can they open files in FoxTerm, its browser, or your ports, open [your screen](#share-your-screen), or see other projects and their names. They do not see the folder of the project, or what was on a screen before they opened it.

**With full access, somebody can do everything that you can do on this computer**, because a shell can. They can read all your files, not only those of the project, and leave a program running that stays after you stop sharing. Only give it to somebody whom you would let sit at your computer. So it takes more:

- You type the name of the person. It is never for a group.
- It only works on a computer that you have let in. Both of you see a code and compare it first, also in the same network, as described in [Over the internet](#over-the-internet).

While somebody types, they have control of the terminal, and others wait. You can always select **Take control**. They can ask you to get it back.

**A terminal can show secrets**: passwords and keys that a program prints, and everything that an AI CLI reads. So do not share a project in which that happens.

FoxTerm tells you when somebody connects from a computer for the first time. The title of a terminal says who is watching it. This also works if they have chosen not to show where they are.

If the project moves to another folder, it is not shared anymore until you share it again.

## Share your screen

Somebody in your organization can also see the screen of your computer, or help you with your mouse and keyboard. This is apart from sharing projects. The computer that shares needs Linux with Wayland.

> [!WARNING]
> They see everything on it: all projects, also those that you do not share, messages, and passwords that are shown.

1. Open **Settings > Remote access**, and select **Share with a member…** under **Screen**.
2. Choose the person and for how long: 1 hour, unless you choose more, and 7 days at most. It is never for a group.
3. Choose what they can do:
   - **Only watch.** They see the screen or window that you share now, until you stop. The next time, you choose again who sees it.
   - **Also use the mouse and keyboard.** [Set up the screen](remote-access.md#open-the-screen-of-the-host) first, turn this on, and type their name. They can then open the screen at any time until it ends, also when you are not there. **They can do everything that you can do on this computer.**

You let in each of their computers first, after both of you have [compared a code](#over-the-internet), also in the same network. They then open the screen with the button next to your name in their sidebar. FoxTerm tells you each time, and the window and the tray menu show who watches.

- You can always take control back, from this computer or your own devices. Somebody in your organization cannot take it from anybody.
- They cannot open or use a locked screen, copy and paste between the two computers, or keep your computer from locking itself.
- Up to three of them can watch at the same time.
- To end it, select **Stop** next to the person. The picture is gone at once. The other **Stop**, next to who watches now, ends it for everybody, also your own devices, until you select **Allow again**. Whoever could only watch then loses it for good.

A screen sends much more than a terminal. If the server does not let screens use its relay, this only works if the two computers find a way without it.

## Groups

An Owner or Admin makes groups in **Settings > Organizations**, in the **Groups** tab of the organization. If you share a project with a group, everybody in it has access, also who is added later. Whoever is taken out of the group loses it a moment later. Groups can watch or propose.

## Members from the directory of your company

If your company has Okta, Microsoft Entra ID, or another directory with SCIM 2.0, it can say who is a member. **Whoever it turns off then loses access here too**, a moment later on each computer that reaches the server.

An Owner selects **Connect…** next to **Company directory**, in the **More** tab of the organization, and enters the address and the token in the settings of the directory. The guide of the server [has the steps](../server/docs/directory.md).

- People in the directory need no invitation: they select **Sign in to a server**, and are in the organization after that. Whoever is signed in there already signs out and in again. If the provider does not confirm their address, an Owner or Admin lets them in.
- The directory only makes Members. It cannot make, change, or remove an Owner.
- Groups from the directory are marked, and are only changed there.

Whoever manages the directory, or has the token, decides who is in its groups, and so who sees what is shared with them. Nobody gets full access that way.

## Use a shared project

Projects that others share with you are in the sidebar, below your own. FoxTerm connects by itself, also while the server is off. If it says that the computer does not answer, it may be off, in another network, or not share anything with you anymore.

If it says that the computer has another key, ask its owner whether they have installed FoxTerm again. Only then select **Trust the new key…**.

Where you may propose, select the pen in the title of an AI session to write in its shared draft, and then **Ask to send**.

Agents cannot use the projects of others, and cannot share yours.

## Over the internet

This needs no VPN and no open port, but a server that has a [relay](../server/docs/install.md#connections-over-the-internet). For the people that you share with, it is off until you turn it on.

1. The owner of the project opens **Settings > Organizations**, and turns on **Allow over the internet** in the **This computer** tab of the organization.
2. The first time, both see a code: the other person in the sidebar, and the owner after selecting **Compare the code…** at the top of the window.
3. Compare it over a phone call, or in another way that you trust. Do not send it through something that the server could read. Both then confirm that the codes are the same.

After that, this computer connects by itself. Another computer of the same person starts with a code again. If you refuse somebody, they cannot ask again for 10 minutes.

FoxTerm tries the local network and a VPN first. The sidebar and **Share…** say whether a connection is **Direct** or **Over the internet**. Remote access has to be on for this too.

Once a computer was let in, both try to leave the relay with the next connection, which is faster and costs the server nothing. The sidebar then says **Over the internet, without the relay**. Many routers allow that, but not all, and neither does a network that blocks UDP: then it stays on the relay. A little still goes to the relay, so that it can end the connection within seconds if somebody is removed.

For this, each of the two computers learns the internet address of the other. Turn off **Leave the relay if possible** if you do not want that.

If the codes are different, do not confirm: somebody may be between you.

### Your own computers

Your own computers reach each other [through the relay](remote-access.md#over-the-internet) too. This is on by default while remote access is on, and needs no code: a computer that is signed in to the same organization with your account can [be added](remote-access.md#connect) without anybody at the other one. You can turn it off with **Over the internet** in **Settings > Remote access**.

They can then do everything that they can do in the same network. The organization has no say in this, and its members get nothing from it. But whoever controls the server or your account can add a computer as yours. The server learns which computers have this on, that two of them connect, and when.

## Take access away

| What you do | When it ends |
|---|---|
| **Share…**, and then **Stop** next to the person | At once, also without the server |
| Remove a member, or one of your own devices, in **Settings > Organizations** | A moment later on each computer that reaches the server |
| Take somebody out of a group | A moment later on each computer that reaches the server |
| Turn off **Allow over the internet** | At once, for everybody who came that way |
| Turn off **Over the internet** in **Settings > Remote access** | At once, for your devices that came that way |
| **Stop** next to the person in **Settings > Remote access**, under **Screen** | At once, for the screen |
| Remove a computer from the list below that setting | At once, if it came over the internet or had full access. It can still watch in the same network |
| Turn off remote access | At once, for everybody |

A computer that does not reach the server does not hear that a member was removed. Then the access ends within a day, when their certificate does. To be sure, also stop sharing on that computer.

What somebody has already seen or copied cannot be taken back. Change a password that they have seen.

Whoever was removed and is invited again is a new member: share the project again. The same is true **if you sign out of the server and in again**: everything that you share there ends with the sign-out.

## Policy and log of the organization

An Owner or Admin can set a policy in the **Policy** tab of the organization: the most that others can do, the longest time to share something, that nobody shares their screen with others, that agents always ask before they send a prompt in a shared project, and that agents cannot use the [wiki](wiki.md#agents). **Share…** shows it. If others can only watch or propose, they cannot use the mouse and keyboard of a shared screen either. The policy can only allow less than what you have chosen, never more, and also counts for what is shared already.

FoxTerm on each computer applies the policy. So it prevents mistakes, but not somebody who changes their FoxTerm on purpose.

**Open the log…**, in the **More** tab, has who joined and left, what was changed, and what members have done on the computers of others: that they connected, watched, took control, asked for or sent a draft, opened or closed a terminal, and watched or controlled a screen. It also says who has exported the [wiki](wiki.md), imported files there, or deleted something in it for good. Owners and Admins see everything, and others only what is about them or their computers. It never has what was typed or shown, the name of a project, only its ID, or the title of a page. You can export it as [JSON Lines](https://jsonlines.org).

The computer that something happened on tells the server. While it cannot, it keeps the last 1,000 events, until FoxTerm quits. The server gets no more than 1,000 events a day about one member from one computer. The log under **Settings > Remote access** on that computer has all of them.

## If the organization has a new key

Usually FoxTerm accepts it by itself, because the old key vouches for it. If not, the old one may have been stolen. **Settings > Organizations** then shows the new key, and until you accept it, nobody in the organization connects to your computer, and it connects to nobody. Compare the key with an Owner over a phone call or in person first.

## What protects what

- Each connection is encrypted between the two computers, with TLS 1.3. Both prove who they are with a certificate of the organization, which is good for a day.
- Your computer decides alone what is shared with whom. A server that somebody has broken into can pretend to be a member **that you already share something with**, and see or propose what they may. It cannot share more, and it does not get full access or the screen, because they need a computer that you have let in. If you suspect that, turn off remote access.
- Before somebody proves who they are, your computer tells them nothing about projects.
- The server knows who shares with whom, but not the names of the projects.
- **The [wiki](wiki.md) and the [boards](board.md) are different: whoever runs the server can read all of them.** So do not write passwords there.
- **[Your chats with bots](../README.md#bots-on-all-your-computers) are too, if you keep them on the server.** They have what the bots have read and what commands returned. Other members do not see them, whatever their role is. Somebody who has broken into the server could also change what a bot is told to do, also one that edits files without asking. Nothing from the server makes a bot start by itself, though: it only works after you have written to it on this computer.
- The relay only copies what is encrypted. It sees which computers are connected, when, from which addresses, and how much they send. Whatever it changes ends the connection.
- Without the relay, a port of its own is open for a few seconds, only for the address of a computer that you have let in, and only for one connection. Whoever uses it has to prove again that they are this computer.
- The code makes sure that no server or relay can send you to another computer, or somebody else to yours. This only works if you really compare it.
- The log under **Settings > Remote access** has who connected, from where, and which terminals they have watched. It never has what was shown.
- As with [your own devices](remote-access.md#what-protects-what), nothing here stops another program that runs as your user.
