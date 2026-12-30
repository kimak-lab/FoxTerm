/**
 * What the comments on a session show. Their texts, quotes, and names are untrusted: they are only ever
 * shown as text, what cannot be seen in them is marked, and a web address is shown as it will be opened.
 */
import type { Comment, CommentThread, CommentWriter } from '#lib/domain/types.ts';
import { visibleName } from '#lib/domain/names.ts';
import { codePoint, HIDDEN_CHARS } from '#lib/domain/viewer.ts';
import { t } from './i18n/index.ts';

/** The limit of the quote of a comment, in code points. The computer that keeps it checks it too. */
export const MAX_QUOTE = 2000;
/** The limit of a comment. A text field counts UTF-16 units, which are never fewer. */
export const MAX_TEXT = 4000;

/** A piece of a text: plain, the mark that stands for a hidden character, or a web address to open. */
export type Piece = { kind: 'text' | 'mark'; text: string } | { kind: 'link'; text: string; url: string };

/** A web address in a text. What is after it, such as the dot of a sentence, is not a part of it. */
const ADDRESS = /https?:\/\/[^\s<>"'`]+/gi;
const AFTER_ADDRESS = /[.,;:!?)\]}]+$/;

/**
 * The address as a link, or nothing if it cannot be told where it leads: with a hidden character in it, or
 * with a name before the host. Its text is what the browser will open, which can differ from what is
 * written, such as for a host with letters that look like others.
 */
function link(written: string): Piece | undefined {
	if (written.search(new RegExp(HIDDEN_CHARS.source, 'u')) >= 0) return;
	let url: URL;
	try {
		url = new URL(written);
	} catch {
		return;
	}
	if (url.username || url.password) return;
	const same = url.href === written || url.href === `${written}/`;
	return { kind: 'link', text: same ? written : url.href, url: url.href };
}

/** A text without web addresses, with its hidden characters marked. */
function marked(text: string): Piece[] {
	const pieces: Piece[] = [];
	let shown = 0;
	for (const { 0: hidden, index } of text.matchAll(HIDDEN_CHARS)) {
		if (index > shown) pieces.push({ kind: 'text', text: text.slice(shown, index) });
		for (const c of hidden) pieces.push({ kind: 'mark', text: codePoint(c.codePointAt(0)!) });
		shown = index + hidden.length;
	}
	if (shown < text.length) pieces.push({ kind: 'text', text: text.slice(shown) });
	return pieces;
}

/** The pieces of a text, to be shown with its line breaks kept. */
export function textPieces(text: string): Piece[] {
	const pieces: Piece[] = [];
	let shown = 0;
	for (const { 0: found, index } of text.matchAll(ADDRESS)) {
		const written = found.replace(AFTER_ADDRESS, '');
		const one = link(written);
		if (!one) continue;
		pieces.push(...marked(text.slice(shown, index)), one);
		shown = index + written.length;
	}
	pieces.push(...marked(text.slice(shown)));
	return pieces;
}

/** A selection of a terminal as a quote: without blank lines around it, and not longer than the limit. */
export function quoteOf(selection: string) {
	const text = selection
		.replace(/\r\n?/g, '\n')
		.replace(/[ \t]+$/gm, '')
		.replace(/^\n+|\n+$/g, '');
	const points = Array.from(text);
	return points.length > MAX_QUOTE ? { quote: points.slice(0, MAX_QUOTE).join(''), cut: true } : { quote: text, cut: false };
}

/** The threads that wait for an answer, and the resolved ones. Both keep their order. */
export function groupThreads(threads: readonly CommentThread[]) {
	return { open: threads.filter((thread) => !thread.resolved), resolved: threads.filter((thread) => thread.resolved) };
}

/** The name of who has done something. computer is the name of the computer that keeps the comments, or "". */
export const writerName = (w: CommentWriter, computer: string) => {
	const name = visibleName(w.person.name || w.device || computer || t('This computer'));
	return w.you ? t('{name} (you)', { name }) : name;
};

/** What a screen reader says for the button that deletes a comment. */
export const deleteLabel = (c: Comment, computer: string) => t('Delete the comment of {name}', { name: writerName(c.author, computer) });

export const commentsLabel = (name: string, open: number) =>
	open ? t('Comments on {name}, {count} not resolved', { name, count: open }) : t('Comments on {name}', { name });
