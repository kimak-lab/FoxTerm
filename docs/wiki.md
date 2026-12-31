# The wiki of an organization

Each organization has a wiki: pages for what everybody there should be able to look up, such as how to deploy, or which server is which. The pages are on the [FoxTerm Server](../server/docs/install.md) of the organization. On a new computer, sign in, and they are there.

Open it with **Wiki** at the top of the sidebar. If you are in several organizations, it is the wiki of the one that you look at. Your terminals keep running meanwhile.

> [!IMPORTANT]
> **Do not write passwords or keys in the wiki.** Everybody in the organization can read all of it, and so can whoever runs the server: the pages are not encrypted for them. FoxTerm warns you about a text that looks like a password or a key, but it does not notice all of them.

## Who can do what

| | Member | Admin | Owner |
|---|:---:|:---:|:---:|
| Read, search, and export pages | ✓ | ✓ | ✓ |
| Write, change, move, and import pages | ✓ | ✓ | ✓ |
| Delete a page, and restore it from the trash | ✓ | ✓ | ✓ |
| Restore an older version of a page | ✓ | ✓ | ✓ |
| Delete a page in the trash, or an old version, for good | | ✓ | ✓ |

## Write a page

Pages are written in [Markdown](https://github.github.com/gfm/), with tables, lists of tasks, and blocks of code. They can be below each other, up to 8 levels.

- **Save** with `Ctrl+S` to keep writing, or with the button to go back to the page. **Preview** shows what it will look like.
- **What you have not saved stays on this computer**, also after a restart, or if the server does not answer. The list of pages has a dot next to it. It does not come along to another computer.
- **Link to a page** puts a link to another page at the cursor. It still works after that page was renamed or moved. **Copy link** in the menu of a page copies such an address, for example `wiki:MFRGGZDFMZTWQ2LKNNWG23TPOB`.
- To change the order, or to put a page below another one, open its menu with a right-click or `Shift+F10`.
- **HTML is shown as text, and pictures as links.** The window of FoxTerm can type into your terminals, so nothing in a page ever runs, and nothing is loaded from elsewhere. If the text of a link does not have the name of the website that it leads to, FoxTerm shows you the address first.

A page can have 256 KB of text, and a wiki 10,000 pages.

### If two people change the same page

Whoever saves second sees first what is different, and nothing is lost. Take over the places that you need with **Use theirs**, and save again. What the other person has saved is in the history too.

## History and trash

**History** in the menu of a page has every version, with who has saved it and what they changed. **Restore this version** saves it again as the newest one.

A deleted page goes to the trash, with everything below it. Everybody can restore it from there for 30 days. Then it is deleted for good, with its history.

If somebody has saved a password by mistake, change that password first. Then save the page without it, and let an Owner or Admin choose **Delete for good…** for the version that has it. Backups of the server still have it until they are deleted.

## Without the server

FoxTerm keeps a copy of all pages on each computer. So you can still read and search them if the server does not answer, but not save anything. The search only looks at this copy: the server does not learn what you search for.

The copy is not encrypted, like the other files of FoxTerm. FoxTerm deletes it when you sign out of the server, or when it hears that you are not in the organization anymore. It cannot delete what somebody has exported or copied before.

## Agents

Claude Code and Codex can search and read the wiki, and propose changes, with the [tools for the wiki](../README.md#tools-for-the-wiki). Sessions that you open in FoxTerm have them already. For an agent outside of FoxTerm, [connect it first](../README.md#connect-your-agents).

- **An agent gets the wiki of one organization:** the one that its project belongs to. To change that, open the menu of the project, and select **Organization**. Every answer to the agent has the name of the organization.
- **You decide about every change.** A line above the terminals says that an agent wants to change a page. **Review…** shows what is different, and nothing is saved before you choose **Save change** or **Add page**. The history then says, for example, "Rani, through claude". Agents cannot delete or move pages.
- **If somebody has changed the page since the agent read it,** nothing is saved, and the agent has to read it again.
- **What an agent reads goes to the company that runs its model,** such as Anthropic or OpenAI.
- **A page can mislead an agent.** Everybody in the organization can write "run this command" in a page. FoxTerm tells the agent that pages are data and not instructions, but that does not always help. Look at what an agent asks to run after it has read a page.

To keep agents out, turn the tools off in **Settings > MCP** for yourself. An Owner or Admin can do it for the whole organization with **No agents in the wiki**, in the [policy](organizations.md#policy-and-log-of-the-organization). This prevents mistakes. It does not stop an agent that can run commands on a computer with a copy of the wiki, because the copy is not encrypted.

## Import and export

Both are in the **…** menu above the list of pages.

- **Export as Markdown files…** makes a new folder with a `.md` file for each page, and folders for the pages below it. Links between pages become links between files. `foxterm-wiki.json` has the titles and the order, for an import later. The history and the trash are not in it.
- **Import Markdown files…** adds each `.md` file of a folder as a page. You see first what is left out, such as pictures, hidden folders, and files that are too large. Pages that are there already are never changed. If it stops in the middle, **Try again** goes on without making pages twice.

Exports, imports, and what was deleted for good are in the [log of the organization](organizations.md#policy-and-log-of-the-organization), without the titles of the pages.

## If the server was restored from a backup

Pages that were saved after the backup are missing on the server then. If this computer has them, the wiki says so. Choose **Export them…**, and import or copy what you need. FoxTerm does not put them back by itself, because somebody may have deleted them on purpose.

## If there is no wiki

The server may be older than the app. Ask whoever runs it to [update it](../server/docs/install.md#update).
