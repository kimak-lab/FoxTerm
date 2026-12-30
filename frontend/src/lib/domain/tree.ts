/**
 * The file tree as a flat list of rows, so that only the rows on screen have to be drawn. Paths are
 * relative to the project folder and separated by "/", and "" is that folder itself.
 */
import { t } from './i18n/index.ts';

export interface Entry {
	name: string;
	dir: boolean;
}

/** What is known about a folder. It is being loaded while it has neither entries nor an error. */
export interface Folder {
	entries?: readonly Entry[];
	/** The folder has entries that are not here. */
	truncated?: boolean;
	error?: string;
}

export type Row =
	| {
			kind: 'entry';
			/** Identifies the row, also after folders were opened or loaded. It is the path. */
			key: string;
			path: string;
			name: string;
			dir: boolean;
			expanded: boolean;
			level: number;
			position: number;
			count: number;
	  }
	| {
			/** Says something about a folder. */
			kind: 'loading' | 'empty' | 'error' | 'truncated';
			key: string;
			/** The folder. */
			path: string;
			level: number;
			text: string;
	  };

export const join = (folder: string, name: string) => (folder ? `${folder}/${name}` : name);

export const parentOf = (path: string) => path.slice(0, Math.max(path.lastIndexOf('/'), 0));

/** The folders that are on screen: the project folder, and the open ones with all around them open. */
export function shownFolders(expanded: ReadonlySet<string>): string[] {
	const shown = [''];
	// A parent sorts before what is in it, so it has been looked at by then.
	const open = new Set(shown);
	for (const path of [...expanded].sort()) {
		if (open.has(parentOf(path))) {
			open.add(path);
			shown.push(path);
		}
	}
	return shown;
}

export function flatten(folders: ReadonlyMap<string, Folder>, expanded: ReadonlySet<string>): Row[] {
	const rows: Row[] = [];
	function add(folder: string, level: number) {
		// Two slashes cannot be in a path, so these keys differ from those of the entries.
		const note = (kind: 'loading' | 'empty' | 'error' | 'truncated', text: string) =>
			rows.push({ kind, key: `${folder}//${kind}`, path: folder, level, text });
		const { entries, truncated, error } = folders.get(folder) ?? {};
		if (error !== undefined) return void note('error', error);
		if (!entries) return void note('loading', t('Loading…'));
		entries.forEach(({ name, dir }, i) => {
			const path = join(folder, name);
			const open = dir && expanded.has(path);
			rows.push({ kind: 'entry', key: path, path, name, dir, expanded: open, level, position: i + 1, count: entries.length });
			if (open) add(path, level + 1);
		});
		if (truncated) note('truncated', t('Not all entries of this folder are shown.'));
		else if (!entries.length) note('empty', t('This folder is empty.'));
	}
	add('', 1);
	return rows;
}

/** Where the keyboard is: the row with the key, or the closest folder around it that is shown. */
export function indexOf(rows: readonly Row[], key: string): number {
	let i = rows.findIndex((r) => r.key === key);
	// A row about a folder can be replaced by what is in it.
	const [path, note] = key.split('//');
	for (let k = note ? path : parentOf(path); i < 0 && k; k = parentOf(k)) i = rows.findIndex((r) => r.key === k);
	return Math.max(i, 0);
}

export type Action =
	| { type: 'move'; index: number }
	| { type: 'expand' | 'collapse' | 'open' | 'retry'; path: string };

/** What a key does with the row at index. page is the number of rows that fit on screen. */
export function keyAction(rows: readonly Row[], index: number, key: string, page: number): Action | undefined {
	const row = rows[index];
	if (!row) return;
	const move = (i: number): Action => ({ type: 'move', index: Math.min(Math.max(i, 0), rows.length - 1) });
	const folder = row.kind === 'entry' && row.dir;
	switch (key) {
		case 'ArrowUp':
			return move(index - 1);
		case 'ArrowDown':
			return move(index + 1);
		case 'PageUp':
			return move(index - page);
		case 'PageDown':
			return move(index + page);
		case 'Home':
			return move(0);
		case 'End':
			return move(rows.length - 1);
		case 'ArrowRight':
			if (!folder) return;
			if (!row.expanded) return { type: 'expand', path: row.path };
			return rows[index + 1]?.level > row.level ? move(index + 1) : undefined;
		case 'ArrowLeft': {
			if (folder && row.expanded) return { type: 'collapse', path: row.path };
			const parent = rows.findLastIndex((r, i) => i < index && r.level < row.level);
			return parent >= 0 ? move(parent) : undefined;
		}
		case 'Enter':
		case ' ':
			if (row.kind === 'error') return { type: 'retry', path: row.path };
			if (row.kind !== 'entry') return;
			if (!row.dir) return { type: 'open', path: row.path };
			return { type: row.expanded ? 'collapse' : 'expand', path: row.path };
	}
}

/**
 * The next entry whose name starts with the typed text, after the row at index. A longer text also
 * matches that row itself.
 */
export function typeAhead(rows: readonly Row[], index: number, text: string): number | undefined {
	const prefix = text.toLowerCase();
	const first = text.length > 1 ? index : index + 1;
	for (let n = 0; n < rows.length; n++) {
		const i = (first + n) % rows.length;
		const row = rows[i];
		if (row.kind === 'entry' && row.name.toLowerCase().startsWith(prefix)) return i;
	}
}

/** The rows to draw: the ones on screen and a few around them. */
export function visibleRange(scrollTop: number, height: number, rowHeight: number, count: number, extra = 10): [number, number] {
	const start = Math.min(Math.max(Math.floor(scrollTop / rowHeight) - extra, 0), count);
	const end = Math.min(Math.ceil((scrollTop + height) / rowHeight) + extra, count);
	return [start, Math.max(end, start)];
}

/** How far to scroll, so that the row at index is on screen. */
export function scrollToRow(scrollTop: number, height: number, rowHeight: number, index: number): number {
	const top = index * rowHeight;
	if (top < scrollTop) return top;
	return Math.max(scrollTop, top + rowHeight - height);
}
