import type { Editor, Settings } from './types.ts';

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

/** Where the editor finds the project, for one of another computer. FoxTerm has no part in that connection. */
export const over = (computer?: string) => (computer ? `, on ${computer} over ssh` : '');

/** Says what a button does. */
export const openLabel = (editor: Pick<Editor, 'name'>, computer?: string) => `Open in ${editor.name}${over(computer)}`;
