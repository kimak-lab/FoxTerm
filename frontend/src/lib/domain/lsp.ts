/**
 * What the file viewer does with the answers of language servers. Their texts come from the files of
 * the project, such as doc comments, so they are only ever put into text nodes, never made into HTML.
 */

import type { Text } from '@codemirror/state';
import { HIDDEN_CHARS } from '#lib/domain/viewer.ts';
import { t, tn } from './i18n/index.ts';

/** A place in a file. Both are counted from 1, and the column in UTF-16 code units. */
export interface Position {
	line: number;
	column: number;
}

/** One error or warning, as Go gives it. */
export interface Problem extends Position {
	endLine: number;
	endColumn: number;
	severity: string;
	message: string;
	source: string;
}

export function positionOf(doc: Text, pos: number): Position {
	const line = doc.lineAt(pos);
	return { line: line.number, column: pos - line.from + 1 };
}

/** Where a place is in a text, which may have become shorter since the server saw it. */
export function offsetOf(doc: Text, { line, column }: Position): number {
	if (line > doc.lines) return doc.length;
	const { from, to } = doc.line(Math.max(line, 1));
	return Math.min(from + Math.max(column - 1, 0), to);
}

/** The text to underline for a problem: at least one character, if there is one there. */
export function rangeOf(doc: Text, problem: Problem): { from: number; to: number } {
	const from = offsetOf(doc, problem);
	let to = Math.max(from, offsetOf(doc, { line: problem.endLine, column: problem.endColumn }));
	if (to === from && from < doc.lineAt(from).to) to++;
	return { from, to };
}

export const severityOf = (severity: string) =>
	severity === 'warning' || severity === 'info' || severity === 'hint' ? severity : 'error';

export function counts(problems: readonly Problem[]): { errors: number; warnings: number; notes: number; text: string } {
	const count = (...kinds: string[]) => problems.filter((p) => kinds.includes(severityOf(p.severity))).length;
	const [errors, warnings, notes] = [count('error'), count('warning'), count('info', 'hint')];
	const text = [
		errors && tn(errors, '{count} error', '{count} errors'),
		warnings && tn(warnings, '{count} warning', '{count} warnings'),
		notes && tn(notes, '{count} note', '{count} notes')
	]
		.filter(Boolean)
		.join(', ');
	return { errors, warnings, notes, text: text || t('No errors or warnings') };
}

/** The server that is asked about a file, by the ending of its name. */
export const serverFor = <T extends { extensions: string[] | null }>(servers: readonly T[] | null | undefined, path: string) =>
	servers?.find((s) => s.extensions?.some((ending) => path.toLowerCase().endsWith(ending)));

/**
 * Puts a text from a server into parent, as text. Characters that cannot be seen, such as ones that
 * change the direction of text, are marked as in the file.
 */
export function appendText(
	parent: Node,
	text: string,
	mark: (code: number) => Node,
	doc: Pick<Document, 'createTextNode'> = document
): void {
	const plain = text.replaceAll('\r\n', '\n');
	let shown = 0;
	const append = (to: number) => {
		if (to > shown) parent.appendChild(doc.createTextNode(plain.slice(shown, to)));
	};
	for (const { 0: hidden, index } of plain.matchAll(HIDDEN_CHARS)) {
		append(index);
		for (const c of hidden) parent.appendChild(mark(c.codePointAt(0)!));
		shown = index + hidden.length;
	}
	append(plain.length);
}
