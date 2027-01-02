# The boards of an organization

> [!NOTE]
> Boards are not in a release yet. Until sprints are ready, they are only there if FoxTerm starts with `FOXTERM_BOARD=1`.

A board shows the work of a team as cards in columns, such as To do, In progress, Review, and Done. Each card is an issue with a number of its own, such as `SHOP-12`. The boards are on the [FoxTerm Server](../server/docs/install.md) of the organization, so everybody there sees the same ones. A change shows up on the other computers right away.

Open them with **Board** at the top of the sidebar. If you are in several organizations, they are the ones of the organization that you look at. Your terminals keep running meanwhile.

> [!IMPORTANT]
> **Do not write passwords or keys in an issue.** Everybody in the organization can read all boards, and so can whoever runs the server: they are not encrypted for them. Look at a screenshot before you add it.

## Who can do what

| | Member | Admin | Owner |
|---|:---:|:---:|:---:|
| Read, search, and export | ✓ | ✓ | ✓ |
| Add, change, and move issues | ✓ | ✓ | ✓ |
| Delete an issue, and restore it from the trash | ✓ | ✓ | ✓ |
| Comment, and change or delete your own comments | ✓ | ✓ | ✓ |
| Delete the comments of others | | ✓ | ✓ |
| Create a board, and change its columns and settings | | ✓ | ✓ |
| Delete a board, or an issue or image for good | | ✓ | ✓ |

## Boards and columns

The key of a board, such as `SHOP`, is in the number of each issue. It cannot change later, because people use these numbers elsewhere, for example in the names of branches.

**Board settings…** in the menu of the board has the columns. Each one counts as To do, In progress, or Done, whatever its name is. A limit for a column is only a reminder: the number of cards turns red if there are more. Before a column with issues goes, you choose where they go.

An organization can have 50 boards with 20,000 issues in all, and a board 10 columns.

## Issues

- **Type** is a story, a task, a bug, or an epic. An epic has other issues in it, and shows how many of them are done. It is in the backlog, and not in a column.
- **The description and the comments** are written in [Markdown](https://github.github.com/gfm/), as in the [wiki](wiki.md#write-a-page). A list of tasks is good for small steps.
- **What you have not saved stays on this computer**, also after a restart, or if the server does not answer.
- **History** has who changed what. **Show** has an older description, which you can restore.

Issues that were done more than 14 days ago are not on the board anymore. The search still finds them.

### Move cards

Drag a card to where it belongs. Without a mouse, go to a card with `Tab` and the arrow keys, open its menu with `Shift+F10`, and choose **Move to**. A right-click opens the same menu.

Board and Backlog have the same order. In the backlog, select several issues to move, assign, or delete them together.

### Images

Paste a screenshot into the description or a comment, or choose a file with the button next to it. FoxTerm takes PNG and JPEG files of up to 20 MB, makes large ones smaller, and removes what a photo says about where it was taken. An issue can have 20 images, with those in its comments.

Images from the internet are only shown as links.

### If two people change the same issue

Changes to different parts of an issue never get in the way of each other. If somebody else has changed the same part first, such as the column, FoxTerm says who, and shows what they chose. For the title and the description, you see what is different before you save again.

## Trash

A deleted issue stays in the trash for 30 days with its comments and images, and everybody can restore it. Then it is deleted for good. Its number is never used again. If you delete an epic, the issues in it stay.

If somebody has posted a password by mistake, change that password first. Delete the comment, or delete the image for good. An older description stays in the history until the issue is deleted for good. Backups of the server still have all of it until they are deleted.

## Without the server

FoxTerm keeps a copy of all boards on each computer. So you can still read and search them if the server does not answer, but not change anything. Images are only there if you have looked at them on this computer before.

The copy is not encrypted, like the other files of FoxTerm. FoxTerm deletes it when you sign out of the server, or when it hears that you are not in the organization anymore.

## Export

**Export…** in the menu of the board makes a new folder with a `.csv` file for a spreadsheet, a `.json` file with everything, also the comments, and the images. The [log of the organization](organizations.md#policy-and-log-of-the-organization) has who has exported how many issues, without their titles.

## Agents

Agents cannot read or change boards yet.

## If the server was restored from a backup

What was written after the backup is missing on the server then. If this computer has it, the board says so. Choose **Export…**, and add again what you need.

## If there is no board

The server may be older than the app. Ask whoever runs it to [update it](../server/docs/install.md#update).
