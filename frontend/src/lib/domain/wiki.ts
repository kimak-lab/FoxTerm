/** The tree, the links, and the differences of wiki pages. All of it was written by other people. */
import type { Row } from './tree.ts';
import type { WikiListed } from './types.ts';
import { lineHunks, textLines } from './viewer.ts';

/** As in protocol/api. The server checks them. */
export const MAX_TITLE = 200;
export const MAX_BODY = 256 * 1024;
export const MAX_DEPTH = 8;

type Page = Pick<WikiListed, 'id' | 'parent' | 'title'>;

/** A page in the tree. Like a folder there, it is opened and closed if there are pages below it. */
export type PageRow = Extract<Row, { kind: 'entry' }>;

function byParent<P extends Page>(pages: readonly P[]) {
	const below = new Map<string, P[]>();
	for (const p of pages) {
		const list = below.get(p.parent);
		if (list) list.push(p);
		else below.set(p.parent, [p]);
	}
	return below;
}

/** The rows of the tree. pages are in the order in which the app has them, with a parent before its children. */
export function rowsOf(pages: readonly Page[], open: ReadonlySet<string>): PageRow[] {
	const below = byParent(pages);
	const rows: PageRow[] = [];
	const add = (parent: string, level: number) =>
		below.get(parent)?.forEach((p, i, list) => {
			const dir = below.has(p.id);
			const expanded = dir && open.has(p.id);
			rows.push({ kind: 'entry', key: p.id, path: p.id, name: p.title, dir, expanded, level, position: i + 1, count: list.length });
			if (expanded) add(p.id, level + 1);
		});
	add('', 1);
	return rows;
}

/** The pages above one, the top first. */
export function above<P extends Page>(pages: readonly P[], id: string): P[] {
	const byId = new Map(pages.map((p) => [p.id, p]));
	const out: P[] = [];
	for (let p = byId.get(byId.get(id)?.parent ?? ''); p && out.length < MAX_DEPTH; p = byId.get(p.parent)) out.unshift(p);
	return out;
}

/** A page and everything below it. */
export function within(pages: readonly Page[], id: string): Set<string> {
	const out = new Set([id]);
	for (const p of pages) if (out.has(p.parent)) out.add(p.id);
	return out;
}

/** Where a page goes: below parent, or to the top if that is "", and before another one there, or behind all if that is "". */
export interface Spot {
	parent: string;
	before: string;
}

/** One place up or down among the pages with the same parent, or undefined at the end. */
export function step(pages: readonly Page[], id: string, by: -1 | 1): Spot | undefined {
	const page = pages.find((p) => p.id === id);
	if (!page) return;
	const list = pages.filter((p) => p.parent === page.parent);
	const at = list.findIndex((p) => p.id === id);
	if (by < 0) return at > 0 ? { parent: page.parent, before: list[at - 1].id } : undefined;
	return at < list.length - 1 ? { parent: page.parent, before: list[at + 2]?.id ?? '' } : undefined;
}

/** The pages that a page can go below: not itself, nothing below it, and nothing where it would be too deep. */
export function parentsFor(pages: readonly Page[], id: string): Page[] {
	const own = within(pages, id);
	const depth = new Map<string, number>([['', 0]]);
	for (const p of pages) depth.set(p.id, (depth.get(p.parent) ?? 0) + 1);
	const height = Math.max(...[...own].map((p) => depth.get(p) ?? 1)) - (depth.get(id) ?? 1) + 1;
	return pages.filter((p) => !own.has(p.id) && depth.get(p.id)! + height <= MAX_DEPTH);
}

export type WikiLink = { page: string; part: string } | { part: string } | { url: string };

/** Where a link of a page goes, or undefined if it must not be followed. */
export function linkOf(address: string): WikiLink | undefined {
	if (address.startsWith('#')) return address.length > 1 ? { part: decode(address.slice(1)) } : undefined;
	const page = /^wiki:([A-Z2-7]{26})(?:#(.*))?$/.exec(address);
	if (page) return { page: page[1], part: decode(page[2] ?? '') };
	let url: URL;
	try {
		url = new URL(address);
	} catch {
		return;
	}
	return ['http:', 'https:', 'mailto:'].includes(url.protocol) ? { url: url.href } : undefined;
}

function decode(part: string) {
	try {
		return decodeURIComponent(part);
	} catch {
		return part;
	}
}

/** The name of a heading in the address of a link, as other Markdown tools make it. */
export const slug = (text: string) =>
	text
		.toLowerCase()
		.replace(/[^\p{L}\p{N}\s_-]/gu, '')
		.trim()
		.replace(/\s+/g, '-');

/** Characters that would end the text of a link in Markdown. */
export const linkText = (title: string) => title.replace(/[\\[\]`*_<>]/g, '\\$&');

export type DiffRow = { kind: 'same' | 'added' | 'removed'; text: string } | { kind: 'gap'; count: number };

/** What has changed between two texts, with some lines around it. It is empty if they are the same. */
export function diffOf(before: string, after: string, around = 3): DiffRow[] {
	// Nothing has no lines, not an empty one.
	const a = before ? textLines(before) : [];
	const b = after ? textLines(after) : [];
	const rows: DiffRow[] = [];
	const hunks = lineHunks(a, b);
	let at = 0;
	hunks.forEach((h, i) => {
		const start = i ? Math.min(at + around, h.fromA) : at;
		for (; at < start; at++) rows.push({ kind: 'same', text: a[at] });
		const next = Math.max(h.fromA - around, at);
		if (next > at) rows.push({ kind: 'gap', count: next - at });
		for (at = next; at < h.fromA; at++) rows.push({ kind: 'same', text: a[at] });
		for (; at < h.toA; at++) rows.push({ kind: 'removed', text: a[at] });
		for (let n = h.fromB; n < h.toB; n++) rows.push({ kind: 'added', text: b[n] });
	});
	if (!hunks.length) return [];
	for (const end = Math.min(at + around, a.length); at < end; at++) rows.push({ kind: 'same', text: a[at] });
	if (at < a.length) rows.push({ kind: 'gap', count: a.length - at });
	return rows;
}

const secrets = [
	/-----BEGIN [A-Z ]*PRIVATE KEY-----/,
	/\b(?:AKIA|ASIA)[A-Z0-9]{16}\b/,
	/\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|glpat-[\w-]{20,})/,
	/\bsk-[\w-]{20,}/,
	/\bxox[abprs]-[\w-]{10,}/,
	/\bAIza[\w-]{35}\b/,
	/\beyJ[\w-]{10,}\.eyJ[\w-]{10,}\.[\w-]{10,}/,
	// Not what only says where a password is, such as password: <ask Rani> or password=$PASSWORD.
	/(?:password|passwd|kata sandi|secret|api[_ -]?key|token)["'`*]*\s*[:=]\s*["'`]?(?![<${\[(*…])(?=\S*\d)[^\s"'`]{8,}/i,
	/\b[a-z][a-z0-9+]*:\/\/[^\s/:@<${]+:(?![<${*])[^\s/:@]{4,}@/i
];

/** Whether a text seems to have a password or a key in it. Everybody in the organization can read a page, and its old revisions too. */
export const hasSecret = (text: string) => secrets.some((s) => s.test(text));
