/** Reads Markdown with the parser that the editor uses too. It makes no HTML, see domain/markdown.ts. */
import type { SyntaxNode } from '@lezer/common';
import { highlightCode, tagHighlighter, tags } from '@lezer/highlight';
import { GFM, parser as commonmark } from '@lezer/markdown';
import { plainText, type Align, type Block, type Inline, type Item, type Token } from '#lib/domain/markdown.ts';
import { slug } from '#lib/domain/wiki.ts';
import { languageNamed } from '#lib/infra/languages.ts';

const parser = commonmark.configure(GFM);

/** How deep lists and quotes can be in each other. What is deeper is shown as text. */
const MAX_NESTING = 40;

const entities: Record<string, string> = {
	amp: '&', lt: '<', gt: '>', quot: '"', apos: "'", nbsp: '\u00a0', copy: '©', reg: '®', trade: '™', hellip: '…', mdash: '—', ndash: '–',
	laquo: '«', raquo: '»', lsquo: '‘', rsquo: '’', ldquo: '“', rdquo: '”', bull: '•', middot: '·', times: '×', deg: '°', euro: '€', rarr: '→', larr: '←'
};

function entity(text: string) {
	const number = /^&#(?:x([\da-f]+)|(\d+));$/i.exec(text);
	if (!number) return entities[text.slice(1, -1)] ?? text;
	const code = number[1] ? parseInt(number[1], 16) : Number(number[2]);
	return code > 0 && code <= 0x10ffff && !(code >= 0xd800 && code <= 0xdfff) ? String.fromCodePoint(code) : '\ufffd';
}

const unescape = (text: string) => text.replace(/\\([!-/:-@[-`{-~])/g, '$1').replace(/&(?:#\w+|\w+);/g, entity);

const label = (text: string) => text.replace(/\s+/g, ' ').trim().toLowerCase();

const marks = new Set(['EmphasisMark', 'StrikethroughMark', 'CodeMark', 'HeaderMark', 'QuoteMark', 'LinkMark', 'TaskMarker', 'ListMark']);

function* childrenOf(node: SyntaxNode) {
	for (let c = node.firstChild; c; c = c.nextSibling) yield c;
}

/** The blocks of a text. */
export function parseMarkdown(source: string): Block[] {
	const root = parser.parse(source).topNode;
	const slice = (n: { from: number; to: number }) => source.slice(n.from, n.to);
	const references = new Map<string, string>();
	const slugs = new Map<string, number>();

	function address(node: SyntaxNode | null) {
		if (!node) return '';
		const text = slice(node);
		return unescape(text.startsWith('<') && text.endsWith('>') ? text.slice(1, -1) : text);
	}

	function collect(node: SyntaxNode, depth: number) {
		for (const c of childrenOf(node)) {
			if (c.name === 'LinkReference') {
				const name = label(slice(c.getChild('LinkLabel') ?? c).slice(1, -1));
				if (!references.has(name)) references.set(name, address(c.getChild('URL')));
			} else if (depth < MAX_NESTING && ['Blockquote', 'BulletList', 'OrderedList', 'ListItem'].includes(c.name)) collect(c, depth + 1);
		}
	}
	collect(root, 0);

	/** What is between two places of a node. */
	function inline(node: SyntaxNode, from: number, to: number, depth: number): Inline[] {
		const out: Inline[] = [];
		const text = (s: string) => {
			const last = out.at(-1);
			if (!s) return;
			if (last?.type === 'text') last.text += s;
			else out.push({ type: 'text', text: s });
		};
		let at = from;
		for (const c of childrenOf(node)) {
			if (c.from < at || c.to > to) continue;
			text(source.slice(at, c.from));
			at = c.to;
			if (marks.has(c.name)) continue;
			if (depth > MAX_NESTING) {
				text(slice(c));
				continue;
			}
			switch (c.name) {
				case 'Emphasis':
				case 'StrongEmphasis':
				case 'Strikethrough':
					out.push({ type: c.name === 'Emphasis' ? 'em' : c.name === 'Strikethrough' ? 'strike' : 'strong', children: inline(c, c.from, c.to, depth + 1) });
					break;
				case 'InlineCode': {
					const [open, close] = [c.firstChild!, c.lastChild!];
					let code = source.slice(open.to, close.from).replace(/\n/g, ' ');
					if (/^ .* $/.test(code) && code.trim()) code = code.slice(1, -1);
					out.push({ type: 'code', text: code });
					break;
				}
				case 'Link':
				case 'Image':
					link(c);
					break;
				case 'Autolink':
				case 'URL': {
					const shown = c.name === 'URL' ? slice(c) : address(c.getChild('URL'));
					const web = /^[a-z][a-z\d+.-]*:/i.test(shown) ? shown : shown.includes('@') ? `mailto:${shown}` : `https://${shown}`;
					out.push({ type: 'link', address: web, children: [{ type: 'text', text: shown }] });
					break;
				}
				case 'HardBreak':
					out.push({ type: 'break' });
					break;
				case 'Escape':
					text(slice(c).slice(1));
					break;
				case 'Entity':
					text(entity(slice(c)));
					break;
				default: // such as HTMLTag, which is shown as text
					text(slice(c));
			}
		}
		text(source.slice(at, to));
		return out;

		function link(c: SyntaxNode) {
			const [open, close] = c.getChildren('LinkMark');
			if (!open || !close) return text(slice(c));
			const direct = c.getChild('URL');
			const named = c.getChild('LinkLabel');
			const words = source.slice(open.to, close.from);
			const name = label(named && slice(named).length > 2 ? slice(named).slice(1, -1) : words);
			const to = direct ? address(direct) : references.get(name);
			// An empty address in parentheses is a link too, but one that leads nowhere.
			if (to === undefined && source[close.to] !== '(') {
				text(slice(open));
				inline(c, open.to, close.from, depth + 1).forEach((i) => (i.type === 'text' ? text(i.text) : out.push(i)));
				return text(source.slice(close.from, c.to));
			}
			const children = inline(c, open.to, close.from, depth + 1);
			if (c.name === 'Image') out.push({ type: 'image', address: to ?? '', text: plainText(children) });
			else out.push({ type: 'link', address: to ?? '', children });
		}
	}

	const whole = (n: SyntaxNode, depth: number) => trimmed(inline(n, n.from, n.to, depth));

	/** The spaces at the ends belong to the marks around the text. */
	function trimmed(list: Inline[]) {
		const [first, last] = [list[0], list.at(-1)];
		if (first?.type === 'text') first.text = first.text.trimStart();
		if (last?.type === 'text') last.text = last.text.trimEnd();
		return list;
	}

	function blocks(node: SyntaxNode, depth: number): Block[] {
		const out: Block[] = [];
		for (const c of childrenOf(node)) {
			const block = blockOf(c, depth);
			if (block) out.push(block);
		}
		return out;
	}

	function blockOf(c: SyntaxNode, depth: number): Block | undefined {
		if (marks.has(c.name) || c.name === 'LinkReference') return;
		const heading = /^(?:ATX|Setext)Heading(\d)$/.exec(c.name);
		if (heading) {
			const children = whole(c, 0);
			const name = slug(plainText(children));
			const n = slugs.get(name) ?? 0;
			slugs.set(name, n + 1);
			return { type: 'heading', level: Number(heading[1]), slug: n ? `${name}-${n}` : name, children };
		}
		if (depth > MAX_NESTING) return { type: 'html', text: slice(c) };
		switch (c.name) {
			case 'Paragraph':
			case 'Task':
				return { type: 'paragraph', children: whole(c, 0) };
			case 'Blockquote':
				return { type: 'quote', blocks: blocks(c, depth + 1) };
			case 'BulletList':
			case 'OrderedList': {
				const items = c.getChildren('ListItem');
				const first = items[0]?.getChild('ListMark');
				return { type: 'list', ordered: c.name === 'OrderedList', start: first ? parseInt(slice(first)) || 0 : 1, items: items.map((i) => item(i, depth)) };
			}
			case 'FencedCode':
			case 'CodeBlock': {
				const info = c.getChild('CodeInfo');
				return { type: 'code', language: info ? slice(info).split(/\s/)[0] : '', text: c.getChildren('CodeText').map(slice).join('').replace(/\n$/, '') };
			}
			case 'Table':
				return table(c);
			case 'HorizontalRule':
				return { type: 'rule' };
			default:
				return { type: 'html', text: slice(c) };
		}
	}

	function item(node: SyntaxNode, depth: number): Item {
		const mark = node.getChild('Task')?.getChild('TaskMarker');
		return { done: mark ? /x/i.test(slice(mark)) : undefined, blocks: blocks(node, depth + 1) };
	}

	function table(node: SyntaxNode): Block {
		const cells = (row: SyntaxNode) => {
			const out: Inline[][] = [];
			let cell: Inline[] | undefined;
			// An empty cell has no node, so the lines between the cells count.
			for (const c of childrenOf(row)) {
				if (c.name === 'TableCell') cell = whole(c, 0);
				else if (c.name === 'TableDelimiter') {
					if (cell || c.from > row.from) out.push(cell ?? []);
					cell = undefined;
				}
			}
			if (cell) out.push(cell);
			return out;
		};
		const head = node.getChild('TableHeader');
		const line = node.getChild('TableDelimiter');
		const align = (line ? slice(line) : '')
			.replace(/^\s*\|?|\|?\s*$/g, '')
			.split('|')
			.map((s): Align => {
				const [left, right] = [s.trim().startsWith(':'), s.trim().endsWith(':')];
				return left && right ? 'center' : right ? 'right' : left ? 'left' : undefined;
			});
		const width = align.length;
		const fit = (row: Inline[][]) => Array.from({ length: width }, (_, i) => row[i] ?? []);
		return { type: 'table', align, head: fit(head ? cells(head) : []), rows: node.getChildren('TableRow').map((r) => fit(cells(r))) };
	}

	return blocks(root, 0);
}

const kinds = tagHighlighter([
	{ tag: [tags.comment, tags.meta], class: 'comment' },
	{ tag: [tags.keyword, tags.self], class: 'keyword' },
	{ tag: [tags.string, tags.special(tags.string), tags.regexp, tags.attributeValue, tags.inserted], class: 'string' },
	{ tag: [tags.number, tags.bool, tags.atom, tags.color, tags.constant(tags.variableName)], class: 'number' },
	{ tag: [tags.function(tags.variableName), tags.function(tags.propertyName), tags.labelName, tags.heading], class: 'name' },
	{ tag: [tags.typeName, tags.className, tags.namespace, tags.tagName], class: 'type' },
	{ tag: [tags.propertyName, tags.attributeName, tags.deleted, tags.invalid], class: 'property' }
]);

/** Splits code for its colors. It returns nothing for a language that is not known. */
export async function colorize(code: string, language: string): Promise<Token[] | undefined> {
	// Coloring very much of it keeps the window from responding.
	if (!language || code.length > 50_000) return;
	const support = await languageNamed(language)?.load();
	if (!support) return;
	const out: Token[] = [];
	highlightCode(
		code,
		support.language.parser.parse(code),
		kinds,
		(text, kind) => out.push({ text, kind: kind || undefined }),
		() => out.push({ text: '\n' })
	);
	return out;
}
