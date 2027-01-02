/**
 * The Indonesian texts, one file per part of the page. The keys are the English texts, see CONTRIBUTING.md.
 *
 * Style: the user is "Anda". These stay English: terminal, project, organization, relay, worktree, prompt, server,
 * browser, shell, session, branch, and commit. A button or menu that a sentence names is written as it is translated.
 */
import { board } from './board.ts';
import { bots } from './bots.ts';
import { browser } from './browser.ts';
import { checks } from './checks.ts';
import { common } from './common.ts';
import { domain } from './domain.ts';
import { editors } from './editors.ts';
import { files } from './files.ts';
import { organization } from './organization.ts';
import { projects } from './projects.ts';
import { remote } from './remote.ts';
import { screen } from './screen.ts';
import { settings } from './settings.ts';
import { shell } from './shell.ts';
import { terminal } from './terminal.ts';
import { wiki } from './wiki.ts';
import { worktrees } from './worktrees.ts';

export const catalogs = { board, bots, browser, checks, common, domain, editors, files, organization, projects, remote, screen, settings, shell, terminal, wiki, worktrees };

export const id = { ...common, ...domain, ...board, ...bots, ...browser, ...checks, ...editors, ...files, ...organization, ...projects, ...remote, ...screen, ...settings, ...shell, ...terminal, ...wiki, ...worktrees };
