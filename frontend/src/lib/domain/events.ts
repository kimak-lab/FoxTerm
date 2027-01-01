import type { BotItem } from './types.ts';

// The data of the events that the generated types do not have, as the services of the app send it.

/** The data of the "files-changed" event. */
export interface FileChanges {
	projectId: string;
	/** gone tells that there is no folder or file to read at the path anymore. */
	changes: { path: string; folder: boolean; gone: boolean }[];
}

/** The data of the "files-dropped" event. */
export interface FilesDropped {
	terminal: string;
	/** What to paste, each on its own. */
	texts: string[] | null;
	/** Why nothing may be pasted, or "". */
	error: string;
}

/** The data of the "language-changed" event. */
export interface LanguageChange {
	projectId: string;
	/** The errors of the file that is shown have to be asked again. */
	diagnostics: boolean;
}

/** The items of the open chat that are new or different. If seq is not the next one, the page has missed something. */
export interface BotUpdate {
	chat: string;
	seq: number;
	items: BotItem[] | null;
}
