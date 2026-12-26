/**
 * Links in terminals to files of the project. What a terminal shows is not trusted: it can come from
 * any program. So a path only becomes a link once Go has found a file at it inside the project, and a
 * click only opens that file in the read-only viewer.
 */

import type { IBuffer, ILink, ILinkProvider, Terminal } from '@xterm/xterm';

/** A path as it stands in a text, with the place in the file that follows it, if there is one. */
export interface PathMatch {
	/** Where the link starts and ends in the text. */
	start: number;
	end: number;
	path: string;
	line?: number;
	column?: number;
}

// Longer than any path that is worth a link.
const MAX_PATH = 1024;

/** A place in a file after a path, as ":4", ":4:2", "(4)", or "(4,2)". */
const AFTER = /^(?::(\d{1,7})(?::(\d{1,7}))?(?!\d)|\((\d{1,7})(?:,\s?(\d{1,7}))?\))/;

/** What is between quotes can have spaces. A quote within a word, as in "don't", does not count. */
const QUOTED = /(^|[\s([{=:,])(?:"([^"]{1,1024})"|'([^']{1,1024})'|`([^`]{1,1024})`)(?![\p{L}\p{N}_])/gu;

/** A run of characters that can be a path without quotes. */
const TOKEN = /[^\s"'`<>|*?=\u0000-\u001f\u007f]+/g;

const PAIRS: Record<string, string> = { '(': ')', '[': ']', '{': '}' };

const number = (digits: string | undefined) => (digits === undefined ? undefined : Number(digits));

/** Splits "src/a.ts:4:2" or "src/a.ts(4,2)" into the path and the place. length is what of it they take. */
function parseName(name: string): { path: string; line?: number; column?: number; length: number } {
	// The colon after a drive letter is part of the path.
	const colon = name.indexOf(':', /^[A-Za-z]:[\\/]/.test(name) ? 2 : 0);
	const path = colon < 0 ? name : name.slice(0, colon);
	const paren = /\((\d{1,7})(?:,(\d{1,7}))?\)$/.exec(path);
	if (paren) return { path: path.slice(0, paren.index), line: number(paren[1]), column: number(paren[2]), length: path.length };
	const after = colon < 0 ? null : AFTER.exec(name.slice(colon));
	return { path, line: number(after?.[1]), column: number(after?.[2]), length: path.length + (after?.[0].length ?? 0) };
}

/** Where the path starts and ends in a run of characters, without the punctuation and brackets around it. */
function trim(token: string): [number, number] {
	const count: Record<string, number> = { '(': 0, ')': 0, '[': 0, ']': 0, '{': 0, '}': 0 };
	for (const c of token) if (c in count) count[c]++;
	let start = 0;
	let end = token.length;
	while (start < end) {
		const first = token[start];
		const last = token[end - 1];
		const opener = Object.keys(PAIRS).find((o) => PAIRS[o] === last);
		// A call such as "Update(src/a.ts)", which agents print.
		const call = /^[A-Za-z]{1,32}(?=\((?!\d))/.exec(token.slice(start, start + 34));
		if ('.,;:!'.includes(last)) end--;
		else if (opener && count[last] > count[opener]) (count[last]--, end--);
		else if (call) start += call[0].length;
		else if (first in PAIRS && (count[first] > count[PAIRS[first]] || last === PAIRS[first])) {
			if (count[first] <= count[PAIRS[first]]) (count[PAIRS[first]]--, end--);
			count[first]--;
			start++;
		} else break;
	}
	return [start, end];
}

/** A name alone is only taken for a path if it has an extension, or a line number after it. */
const looksLikePath = (path: string, line: number | undefined) =>
	path.length <= MAX_PATH &&
	/[^./\\\d]/.test(path) &&
	!/[\\/]$/.test(path) &&
	(line !== undefined || /[\\/]/.test(path) || /\.[\p{L}\p{N}_-]*\p{L}[\p{L}\p{N}_-]*$/u.test(path));

/**
 * The paths in a line of text, whether there is a file or not. They can overlap, as "a b.ts" in quotes
 * and b.ts do: the first one that there is a file for counts.
 */
export function findPaths(text: string): PathMatch[] {
	const found: PathMatch[] = [];
	const add = (match: PathMatch) => {
		if (looksLikePath(match.path, match.line)) found.push(match);
	};
	// Addresses are not paths, and neither is a part of one. The brackets of a Markdown link are two words.
	const plain = text
		.replace(/[^\s"'`<>]+/g, (word) => (word.includes('://') ? ' '.repeat(word.length) : word))
		.replaceAll('](', '  ');

	for (const match of plain.matchAll(QUOTED)) {
		const content = match[2] ?? match[3] ?? match[4];
		if (content !== content.trim()) continue;
		const start = match.index + match[1].length + 1;
		const close = start + content.length;
		let { path, line, column, length } = parseName(content);
		let end = start + length;
		const after = line === undefined && length === content.length ? AFTER.exec(plain.slice(close + 1)) : null;
		if (after) {
			line = number(after[1] ?? after[3]);
			column = number(after[2] ?? after[4]);
			end = close + 1 + after[0].length;
		}
		add({ start, end, path, line, column });
	}
	for (const match of plain.matchAll(TOKEN)) {
		const [from, to] = trim(match[0]);
		const { path, line, column, length } = parseName(match[0].slice(from, to));
		add({ start: match.index + from, end: match.index + from + length, path, line, column });
	}
	return found;
}

/** Where the paths of a terminal lead from. */
export interface PathContext {
	/** The folder of the project. */
	project: string;
	/** The folder that the terminal was started in. */
	cwd: string;
	windows: boolean;
}

/** An absolute path without ".", "..", and empty parts. Undefined if ".." leads above its root. */
function clean(path: string, windows: boolean): string | undefined {
	const lead = (windows ? /^([A-Za-z]:\/|\/\/|\/)/ : /^\//).exec(path)?.[0];
	if (!lead) return;
	const parts: string[] = [];
	for (const part of path.slice(lead.length).split('/')) {
		if (part === '' || part === '.') continue;
		if (part !== '..') parts.push(part);
		else if (parts.pop() === undefined) return;
	}
	return lead + parts.join('/');
}

/**
 * A path from a terminal, as Go takes it: relative to the folder of the project and separated by "/".
 * Undefined if it leads anywhere else, so that Go is never asked about a path outside of the project,
 * such as one on another computer in the network. Links are up to Go.
 */
export function projectPath(path: string, { project, cwd, windows }: PathContext): string | undefined {
	// Only Windows separates with "\". Elsewhere, it can be a part of a name.
	const slashes = (p: string) => (windows ? p.replaceAll('\\', '/') : p);
	const given = slashes(path);
	// The home folder of the program is not known here.
	if (given === '~' || given.startsWith('~/')) return;
	const drive = /^[A-Za-z]:[\\/]/.test(given);
	if (drive && !windows) return;
	const full = clean(drive || given.startsWith('/') ? given : `${slashes(cwd)}/${given}`, windows);
	let root = clean(slashes(project), windows);
	if (full === undefined || root === undefined) return;
	if (!root.endsWith('/')) root += '/';
	const fold = (p: string) => (windows ? p.toLowerCase() : p);
	if (fold(full.slice(0, root.length)) !== fold(root)) return;
	const inside = full.slice(root.length);
	// A colon after the drive names a stream of a file on Windows.
	return inside && !(windows && inside.includes(':')) ? inside : undefined;
}

/** A line of a terminal, with the rows that it wraps over. */
export interface LogicalLine {
	text: string;
	/** Where each character of text is on screen, from 0. */
	cells: { row: number; col: number; width: number }[];
	/** The line goes on before or after what was read of it. */
	cutStart: boolean;
	cutEnd: boolean;
}

// More than the longest path, on each side of the row that is asked for.
const READ_CHARS = 2048;

/** The line that a row is a part of. Only rows that the terminal has wrapped itself belong together. */
export function readLine(buffer: Pick<IBuffer, 'getLine'>, row: number, cols: number): LogicalLine {
	const most = Math.ceil(READ_CHARS / Math.max(cols, 1));
	const wrapped = (y: number) => buffer.getLine(y)?.isWrapped === true;
	let first = row;
	while (first > 0 && row - first < most && wrapped(first)) first--;
	let last = row;
	while (last - row < most && wrapped(last + 1)) last++;

	let text = '';
	const cells: LogicalLine['cells'] = [];
	for (let y = first; y <= last; y++) {
		const line = buffer.getLine(y);
		if (!line) break;
		const length = Math.min(line.length, cols);
		for (let x = 0; x < length; x++) {
			const cell = line.getCell(x);
			const width = cell?.getWidth();
			// The second half of a wide character has no width.
			if (!cell || !width) continue;
			let chars = cell.getChars();
			// A wide character that did not fit leaves the last column of the row before it empty.
			if (!chars && x === length - 1 && y < last && buffer.getLine(y + 1)?.getCell(0)?.getWidth() === 2) continue;
			chars ||= ' ';
			text += chars;
			for (let i = 0; i < chars.length; i++) cells.push({ row: y, col: x, width });
		}
	}
	return { text, cells, cutStart: wrapped(first), cutEnd: wrapped(last + 1) };
}

/** A file to open, and where in it. path is relative to the folder of the project. */
export interface PathTarget {
	path: string;
	line?: number;
	column?: number;
}

export interface PathLinkOptions {
	/** The project of the terminal and where its paths lead from, or undefined to link nothing. */
	context: () => (PathContext & { projectId: string }) | undefined;
	/** Tells for each path whether there is a file at it in the project. */
	exists: (projectId: string, paths: string[]) => Promise<boolean[]>;
	open: (projectId: string, target: PathTarget) => void;
}

// How many paths of one line are looked up at most, and for how long an answer holds.
const MAX_CHECKED = 16;
const FRESH = 1000;

/**
 * Finds the links of one row at a time, which xterm.js asks for under the mouse, so that output costs
 * nothing. It also asks again whenever a row with a link is drawn again, so there is only one call to
 * Go at a time, and its answers are kept for a moment.
 */
export function pathLinks(
	term: Pick<Terminal, 'cols' | 'hasSelection'> & { buffer: { active: Pick<IBuffer, 'getLine'> } },
	{ context, exists, open }: PathLinkOptions
): ILinkProvider {
	const known = new Map<string, { exists: boolean; at: number }>();
	let latest = 0;
	let checking = false;
	let waiting: (() => void) | undefined;

	return {
		provideLinks(y, callback) {
			const request = ++latest;
			const from = context();
			if (!from) return callback(undefined);
			const { projectId } = from;
			const row = y - 1;
			const { text, cells, cutStart, cutEnd } = readLine(term.buffer.active, row, term.cols);
			const found = findPaths(text)
				.flatMap((match) => {
					// What goes on beyond what was read is not known.
					if ((cutStart && match.start === 0) || (cutEnd && match.end === text.length)) return [];
					if (cells[match.start].row > row || cells[match.end - 1].row < row) return [];
					const path = projectPath(match.path, from);
					return path === undefined ? [] : [{ ...match, path, key: `${projectId}\0${path}` }];
				})
				.slice(0, MAX_CHECKED);

			function answer() {
				if (request !== latest) return;
				const now = Date.now();
				const fresh = (key: string) => now - (known.get(key)?.at ?? -FRESH) < FRESH;
				const unknown = found.filter((match) => !fresh(match.key));
				if (!unknown.length) return finish();
				if (checking) return void (waiting = answer);
				checking = true;
				const paths = [...new Set(unknown.map((match) => match.path))];
				void exists(projectId, paths)
					.catch(() => [] as boolean[])
					.then((result) => {
						if (known.size > 500) known.clear();
						const at = Date.now();
						paths.forEach((path, i) => known.set(`${projectId}\0${path}`, { exists: result[i] === true, at }));
						checking = false;
						const next = waiting ?? answer;
						waiting = undefined;
						next();
					});
			}

			function finish() {
				// The output can have moved on during the call.
				if (readLine(term.buffer.active, row, term.cols).text !== text) return callback(undefined);
				const taken: PathMatch[] = [];
				const links: ILink[] = [];
				for (const match of found) {
					const { start, end, key, path, line, column } = match;
					if (!known.get(key)?.exists || taken.some((other) => start < other.end && other.start < end)) continue;
					taken.push(match);
					const first = cells[start];
					const last = cells[end - 1];
					links.push({
						range: { start: { x: first.col + 1, y: first.row + 1 }, end: { x: last.col + last.width, y: last.row + 1 } },
						text: text.slice(start, end),
						activate(event) {
							// Not for other buttons, nor when the mouse has just selected the path.
							if (event.button === 0 && !term.hasSelection()) open(projectId, { path, line, column });
						}
					});
				}
				callback(links.length ? links : undefined);
			}

			answer();
		}
	};
}
