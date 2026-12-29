# Members from the directory of your company

> **Not tested with a real Okta or Microsoft Entra ID.** It was only tested with requests that we wrote after RFC 7643, RFC 7644, and the public descriptions of both. Try it with a few people first, and check that somebody whom you deactivate there is really out.

If your company has a directory such as Okta or Microsoft Entra ID, that can say who is a member of an organization, and in which groups. The main reason to use it: **somebody who leaves the company loses access without anybody opening FoxTerm.** The directory calls the server over SCIM 2.0, so the server must be reachable for it on TCP port 443, which usually means from the internet.

## How it works

- **Joining.** The directory only says who *may* be a member. They become one when they sign in to the server in FoxTerm, with the same email address. Whoever is signed in already, but is no member, has to sign out and in again.
- **Verified addresses.** As with an invitation, somebody only joins by themselves if the login provider says that the address is theirs. Otherwise they wait, and an Owner or Admin lets them in under Members. **Microsoft Entra ID never says it**, so with Entra as the login provider, that is every new person, once.
- **Leaving.** When somebody is deactivated, deleted, or not assigned any more, they are removed as if an Admin had done it: their computers are out, and their certificates end. If they are activated again, they are a new member after they have signed in again, and what was shared with them before is not. Open invitations for them are cancelled too, but whoever is invited after that is in, also if the directory has turned them off.
- **Roles.** The directory only makes ordinary members. You give roles in FoxTerm. The directory can remove an Admin, but **never an Owner**: it gets an error, and the log has an entry. Change the role of an Owner who leaves, and then let the directory send it again, or remove them yourself.
- **Groups.** A group from the directory can only be changed there, as long as it is on. Groups that you make in FoxTerm stay yours. If the directory sends a group with the same name, it gets an error, so give one of them another name.
- **Removing somebody in FoxTerm.** They stay out, also if the directory still has them and after a restore, until you invite them, or the directory deactivates or deletes them and then sends them again. Turning the directory off and on in FoxTerm also starts over.

### Who was a member before

A member with the same address is connected with the person in the directory, if the login provider has verified the address in the last 90 days. That happens when they sign in, so somebody who is apart for this reason only has to do that again. **If an address went to somebody else within these 90 days, and the account of the person before is still a member, remove that first**: it would get the groups of the new one. Otherwise the two stay apart, and **the directory does not remove that member when they leave.** The settings of the directory in FoxTerm show who that is. To connect them, remove the member, and let them sign out, sign in, and wait to be let in.

### Several organizations on one server

Nobody is asked before a directory makes them a member. So an Owner can put any address into the directory of their organization, and whoever signs in to this server with it is a member there too. That Owner then sees their name, address, and devices, and also the name and address of somebody who waits. It gives no access to what they have in other organizations, and they can leave, but come back when the directory deactivates and activates them. Only let people be Owners on your server whom you trust with that.

## Set it up

An Owner turns on the directory in FoxTerm, for one organization. It shows the address for the directory, such as `https://foxterm.example.com/scim/v2/ID`, and a token, which it only shows once.

The names of the settings below can differ from what you see.

**Okta**

1. Make an app integration for FoxTerm, turn on provisioning with SCIM, and open its settings for the connection.
2. Enter the address as the base URL, `userName` as the unique identifier for users, and HTTP Header as the way to authenticate, with the token.
3. Allow it to create users, update their attributes, and deactivate them. Importing is not needed, nor syncing passwords, which the server ignores.
4. Assign people. To send groups, add them under Push Groups. Assigning a group only sends the people in it.

**Microsoft Entra ID**

1. Under Enterprise applications, make an application of your own that is not in the gallery.
2. Under Provisioning, choose Automatic. Enter the address as the Tenant URL, and the token as the Secret Token. Test the connection.
3. In the mappings for users, `emails[type eq "work"].value` must be the address that people sign in with. If it is empty for some, the server uses `userName` if that is an address, and refuses them otherwise.
4. Assign people and groups, and start provisioning. Entra does not send at once, but in rounds, usually of about 40 minutes. So for somebody who has to be out now, use Provision on demand, or remove them in FoxTerm.

Groups in groups are not supported: assign the ones that have the people in them.

## The token

Whoever has it can, in this one organization:

- let anybody join as an ordinary member, by adding their address,
- remove everybody but the Owners,
- make, change, and delete the groups from the directory, also with Owners and Admins in them, and so reach what is shared with these groups,
- read the names, addresses, and groups that the directory has sent.

They cannot make an Admin or Owner, remove an Owner, touch groups that were made in FoxTerm, read the log, or see what anybody shares. They get to no computer by themselves: for that, somebody has to sign in, and a project has to be shared with them or their group.

So keep it only in the directory. If somebody else may have it, make a new one in FoxTerm, which ends the old one at once, and enter that in the directory. Do the same **when the Owner who has made it leaves or gets another role**: the token goes on working, so that people who leave are still removed, and FoxTerm shows that its maker is no Owner any more.

The server only stores a hash of the token.

## After a restore

The token from before the backup does not work, and whoever had not joined yet is forgotten. First look at the members, as in [Restore](install.md#restore). Then an Owner makes a new token. Enter it in the directory, and let that send everything again, not only what has changed: in Entra, restart provisioning, and in Okta, assign the people and push the groups again. Until then, nobody who leaves is removed.

## Turning it off

Members and groups stay, and you manage them in FoxTerm again. Whoever has not signed in yet cannot join any more. If you turn it on again, the directory has to send everything again. It then gets an error for each group whose name is still there, so delete or rename those first.

## Limits

| | |
|---|---|
| Users in the directory of an organization | 10,000 |
| Groups | 1,000 |
| Requests at once | 1 for each organization. Others wait up to 10 seconds, and then get 429, after which a directory tries again |
| Groups for one person, with the ones made in FoxTerm | 50 |
| Characters in the name of a group | 64 |
| Characters in an email address or a userName | 128 |
| Size of a request | 2 MiB |
| Requests | 25 a second for each organization, or 200 at once |
| Entries that the directory can add to the log in a day by letting people in | 50,000 |

The server supports `eq` filters for `userName`, `externalId`, and `displayName`, pages of up to 100, and PATCH. It does not support bulk requests, sorting, passwords, or ETags. It leaves out attributes that it does not need, such as the job title, without an error.
