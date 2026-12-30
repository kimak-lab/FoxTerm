import type { Editor, Settings } from './types.ts';
import { t } from './i18n/index.ts';

// The editors that a project can be opened in, also one of another computer.

/** What to open of a project. The path is relative to its folder, and "" is that folder itself. */
export interface Place {
	path: string;
	folder: boolean;
	/** Where to go in a file, counted from 1. */
	line?: number;
	column?: number;
}

export const wholeProject: Place = { path: '', folder: true };

/** The editors that are on this computer. */
export const installed = (list: readonly Editor[]) => list.filter((e) => e.path);

/**
 * The editor that was used last for projects of a computer, "" for this one. There is none before the user has chosen
 * one, because each computer can need another.
 */
export const lastUsed = (list: readonly Editor[], last: Settings['editors']['last'], computer: string) =>
	installed(list).find((e) => e.id === last?.[computer]);

/** Says what a button does, also where the editor finds a project of another computer. */
export const openLabel = (editor: Pick<Editor, 'name'>, computer?: string) =>
	computer ? t('Open in {editor}, on {computer}', { editor: editor.name, computer }) : t('Open in {editor}', { editor: editor.name });

/** What the user must know before editors can open projects of another computer. */
export const editorsWarning = (computer: string) =>
	t(
		'While an editor is connected, other programs on this computer, including agents, may be able to use it to run commands on {computer}. FoxTerm also adds a line to the ssh settings of your user, because the editors find the computer there. Editors must be allowed for this device on {computer} too.',
		{ computer }
	);
