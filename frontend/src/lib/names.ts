/**
 * The names of files and folders come from the disk, so from anyone who made a repository. Some
 * characters in them cannot be seen, or change the order of the text around them. They are shown as
 * marks, so that a name cannot pass for another one.
 */

/** A piece of a name: text to show as it is, or the mark that stands for one character. */
export interface Part {
	text: string;
	mark: boolean;
}

/**
 * The characters that emoji are made of. WebKit fails to look behind for a class with characters of
 * both one and two code units, such as \p{Extended_Pictographic}, so these are two classes.
 */
const AFTER_EMOJI = [
	String.raw`\u00A9\u00AE\u203C\u2049\u2122\u2139\u2194-\u21AA\u2300-\u27BF\u2934\u2935\u2B05-\u2B55\u3030\u303D\u3297\u3299`,
	String.raw`\u{1F000}-\u{1FAFF}`
]
	.map((emoji) => `(?<![${emoji}])`)
	.join('');

/**
 * Patterns for a variation selector or a joiner that is not a part of an emoji, for a regular
 * expression with the "u" flag. They look for what is not there, and capture nothing: WebKit also
 * gets captures wrong when another alternative looks behind.
 */
export const STRAY_EMOJI_PARTS = [
	// The selector that makes an emoji of a character, also in a key such as 1️⃣.
	String.raw`${AFTER_EMOJI}\uFE0F(?!\u20E3)`,
	// The joiner of the parts of an emoji, which can follow that selector or a skin tone.
	String.raw`${AFTER_EMOJI}(?<!\uFE0F)\u200D`,
	String.raw`\u200D(?!\p{Extended_Pictographic})`
];

/**
 * Control and format characters, which include the ones that set the direction of text, other
 * characters that are not drawn, spaces other than the plain one, and spaces at the start or the end.
 * The parts of an emoji are not among them.
 */
const HIDDEN = new RegExp(
	[
		String.raw`(?![\uFE0F\u200D])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Default_Ignorable_Code_Point}\u2800]`,
		String.raw`(?! )\p{Zs}`,
		'^ +| +$',
		...STRAY_EMOJI_PARTS
	].join('|'),
	'gu'
);

const codePoint = (c: string) => `U+${c.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}`;

export function nameParts(name: string): Part[] {
	const parts: Part[] = [];
	let shown = 0;
	for (const { 0: hidden, index } of name.matchAll(HIDDEN)) {
		if (index > shown) parts.push({ text: name.slice(shown, index), mark: false });
		for (const c of hidden) parts.push({ text: codePoint(c), mark: true });
		shown = index + hidden.length;
	}
	if (shown < name.length) parts.push({ text: name.slice(shown), mark: false });
	return parts;
}

/** A name as plain text, for tooltips and labels, with the marks between brackets. */
export const visibleName = (name: string) =>
	nameParts(name)
		.map((p) => (p.mark ? `⟨${p.text}⟩` : p.text))
		.join('');
