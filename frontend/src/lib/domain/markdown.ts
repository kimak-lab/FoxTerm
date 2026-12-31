/**
 * What a page of a wiki consists of, once it was read as Markdown. There is no HTML in it: markdown.svelte makes an element for
 * each of these, and shows everything else as text. The page can type into terminals, so nothing in a wiki may ever run.
 */
export type Inline =
	| { type: 'text' | 'code'; text: string }
	| { type: 'strong' | 'em' | 'strike'; children: Inline[] }
	/** An address as it was written. See linkOf for where it may go. */
	| { type: 'link'; address: string; children: Inline[] }
	/** A picture is only shown as a link: loading it would tell its server who reads the page. */
	| { type: 'image'; address: string; text: string }
	| { type: 'break' };

export interface Item {
	/** Undefined if it is not a task. */
	done?: boolean;
	blocks: Block[];
}

export type Align = 'left' | 'center' | 'right' | undefined;

export type Block =
	| { type: 'heading'; level: number; slug: string; children: Inline[] }
	| { type: 'paragraph'; children: Inline[] }
	| { type: 'code'; language: string; text: string }
	/** HTML, which is shown as it was written. */
	| { type: 'html'; text: string }
	| { type: 'quote'; blocks: Block[] }
	| { type: 'list'; ordered: boolean; start: number; items: Item[] }
	| { type: 'table'; align: Align[]; head: Inline[][]; rows: Inline[][][] }
	| { type: 'rule' };

/** The text of something, without how it looks. */
export const plainText = (list: readonly Inline[]): string =>
	list.map((i) => ('children' in i ? plainText(i.children) : 'text' in i ? i.text : ' ')).join('');

/** A piece of code with what it is, for its color. */
export interface Token {
	text: string;
	kind?: string;
}
