/**
 * What the file viewer shows of a file. The text comes from the disk, so from anyone who made a
 * repository: it is only ever shown as text, and what cannot be seen in it is marked.
 */

import { STRAY_EMOJI_PARTS } from '#lib/domain/names.ts';
import { formatNumber, t, tn } from './i18n/index.ts';

/** What Go tells about a file, as far as it matters here. */
export interface FileFacts {
	text: string;
	size: number;
	truncated: boolean;
	binary: boolean;
	replaced: boolean;
	secret: boolean;
	/** Where links led from the path of the file, if there were any. */
	linkedTo: string;
}

export type Shown = 'covered' | 'binary' | 'empty' | 'text';

/** A file with a secret name stays covered until the user asks to see it. */
export function shownOf(file: FileFacts, revealed: boolean): Shown {
	if (file.secret && !revealed) return 'covered';
	if (file.binary) return 'binary';
	return file.text === '' ? 'empty' : 'text';
}

/**
 * Whether what the user asked to see is still what is at the path. "Show" is about one file: it does
 * not hold for another one that a link leads to later, nor for one that was made after the file had
 * been gone. seen is where the links led when the user pressed it.
 */
export const stillRevealed = (seen: string, file: FileFacts, wasGone: boolean): boolean => !wasGone && file.linkedTo === seen;

/**
 * Whether a text is only the start of what was there before. A program that writes a file in place
 * can be caught halfway, so such a read is made again before it is believed.
 */
export const cutShort = (before: string, after: string): boolean => after.length < before.length && before.startsWith(after);

export function sizeText(bytes: number): string {
	if (bytes < 1024) return tn(bytes, '{count} byte', '{count} bytes');
	const units = ['KB', 'MB', 'GB', 'TB'];
	let value = bytes / 1024;
	let unit = 0;
	while (value >= 1024 && unit < units.length - 1) {
		value /= 1024;
		unit++;
	}
	return `${value < 10 ? formatNumber(Math.round(value * 10) / 10) : Math.round(value)} ${units[unit]}`;
}

/** What the user has to know about the text that is shown. */
export function notesOf(file: FileFacts): string[] {
	const notes: string[] = [];
	if (file.truncated) notes.push(t('Only the first 2 MB of this file are shown. The whole file has {size}.', { size: sizeText(file.size) }));
	if (file.replaced) notes.push(t('This file is not UTF-8. What cannot be read is shown as �.'));
	return notes;
}

/**
 * The lines of a text. A carriage return without a line feed does not end a line here, so that it is
 * marked like the other control characters instead of changing what looks like a line.
 */
export const textLines = (text: string): string[] => text.split(/\r?\n/);

/**
 * Coloring a very long line, as in minified files, keeps the window from responding for seconds. A
 * text with such a line is shown without colors.
 */
export const canColor = (lines: readonly string[]): boolean => lines.every((line) => line.length <= 20_000);

/**
 * The characters to mark in the text: control and format characters, which include the ones that set
 * the direction of text, other characters that are not drawn, and spaces other than the plain one.
 * Tabs, and the characters that are parts of an emoji, are not marked.
 */
export const HIDDEN_CHARS = new RegExp(
	[
		String.raw`(?![\t\n\uFE0F\u200D])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\u2800]`,
		String.raw`(?! )\p{Zs}`,
		...STRAY_EMOJI_PARTS
	].join('|'),
	'gu'
);

export const codePoint = (code: number) => `U+${code.toString(16).toUpperCase().padStart(4, '0')}`;

/** A run of lines that differs: the old lines from fromA up to toA became the new ones from fromB up to toB. */
export interface Hunk {
	fromA: number;
	toA: number;
	fromB: number;
	toB: number;
}

// How often the lines between two unchanged ones are searched for more unchanged lines. It keeps the
// time down for contrived files.
const MAX_DEPTH = 32;

/**
 * The runs of lines that differ between two texts, in order. It does not look for the fewest changes:
 * lines that are once in each text hold the two together, so it stays fast for large files.
 */
export function lineHunks(before: readonly string[], after: readonly string[]): Hunk[] {
	const hunks: Hunk[] = [];
	const ranges = [{ fromA: 0, toA: before.length, fromB: 0, toB: after.length, depth: 0 }];
	let range;
	while ((range = ranges.pop())) {
		let { fromA, toA, fromB, toB } = range;
		const { depth } = range;
		while (fromA < toA && fromB < toB && before[fromA] === after[fromB]) fromA++, fromB++;
		while (fromA < toA && fromB < toB && before[toA - 1] === after[toB - 1]) toA--, toB--;
		if (fromA === toA && fromB === toB) continue;
		const anchors =
			fromA < toA && fromB < toB && depth < MAX_DEPTH ? uniqueInBoth(before, fromA, toA, after, fromB, toB) : [];
		if (!anchors.length) {
			hunks.push({ fromA, toA, fromB, toB });
			continue;
		}
		for (const [a, b] of [...anchors, [toA, toB]]) {
			ranges.push({ fromA, toA: a, fromB, toB: b, depth: depth + 1 });
			fromA = a + 1;
			fromB = b + 1;
		}
	}
	return hunks.sort((x, y) => x.fromA - y.fromA || x.fromB - y.fromB);
}

/**
 * The lines that are exactly once in both ranges, as pairs of their places, as many as are in the same
 * order in both.
 */
function uniqueInBoth(
	before: readonly string[],
	fromA: number,
	toA: number,
	after: readonly string[],
	fromB: number,
	toB: number
): [number, number][] {
	// Where a line is, or -1 if it is there more than once.
	const inB = new Map<string, number>();
	for (let i = fromB; i < toB; i++) inB.set(after[i], inB.has(after[i]) ? -1 : i);
	const inA = new Map<string, number>();
	for (let i = fromA; i < toA; i++) inA.set(before[i], inA.has(before[i]) ? -1 : i);
	const pairs: [number, number][] = [];
	for (const [line, a] of inA) {
		const b = inB.get(line) ?? -1;
		if (a >= 0 && b >= 0) pairs.push([a, b]);
	}
	// The map kept the order of the first text. Keep the longest run that also rises in the second.
	const ends: number[] = [];
	const previous: number[] = [];
	for (let i = 0; i < pairs.length; i++) {
		let low = 0;
		let high = ends.length;
		while (low < high) {
			const middle = (low + high) >> 1;
			if (pairs[ends[middle]][1] < pairs[i][1]) low = middle + 1;
			else high = middle;
		}
		previous[i] = low > 0 ? ends[low - 1] : -1;
		ends[low] = i;
	}
	const kept: [number, number][] = [];
	for (let i = ends.at(-1) ?? -1; i >= 0; i = previous[i]) kept.push(pairs[i]);
	return kept.reverse();
}

/** Where a line of the old text is in the new one, or undefined if it has changed or is gone. */
export function keptLine(hunks: readonly Hunk[], line: number): number | undefined {
	let moved = 0;
	for (const { fromA, toA, fromB, toB } of hunks) {
		if (line < fromA) break;
		if (line < toA) return undefined;
		moved = toB - toA;
	}
	return line + moved;
}

/** One change of a text whose lines are joined with "\n", with positions in the old text. */
export interface TextChange {
	from: number;
	to: number;
	insert: string;
}

/**
 * The changes that make the old lines into the new ones, as small as the lines that differ, so that
 * what is selected and seen elsewhere stays where it is.
 */
export function textChanges(before: readonly string[], after: readonly string[], hunks = lineHunks(before, after)): TextChange[] {
	const starts = [0];
	for (const line of before) starts.push(starts.at(-1)! + line.length + 1);
	const length = starts.at(-1)! - 1;
	return hunks.map(({ fromA, toA, fromB, toB }) => {
		const lines = after.slice(fromB, toB);
		let from: number, to: number, insert: string, old: string;
		if (toA < before.length) {
			[from, to] = [starts[fromA], starts[toA]];
			insert = lines.map((line) => `${line}\n`).join('');
			old = before.slice(fromA, toA).map((line) => `${line}\n`).join('');
		} else if (fromA > 0) {
			// The last lines have no line feed after them, so the one before them goes with them.
			[from, to] = [starts[fromA] - 1, length];
			insert = lines.map((line) => `\n${line}`).join('');
			old = before.slice(fromA, toA).map((line) => `\n${line}`).join('');
		} else {
			[from, to] = [0, length];
			insert = lines.join('\n');
			old = before.join('\n');
		}
		// Within the lines, only what differs is replaced, without cutting a character in half.
		const most = Math.min(old.length, insert.length);
		let start = 0;
		while (start < most && old[start] === insert[start]) start++;
		if (start > 0 && isHigh(old.charCodeAt(start - 1))) start--;
		let end = 0;
		while (end < most - start && old[old.length - 1 - end] === insert[insert.length - 1 - end]) end++;
		if (end > 0 && isLow(old.charCodeAt(old.length - end))) end--;
		return { from: from + start, to: to - end, insert: insert.slice(start, insert.length - end) };
	});
}

const isHigh = (code: number) => code >= 0xd800 && code <= 0xdbff;
const isLow = (code: number) => code >= 0xdc00 && code <= 0xdfff;
