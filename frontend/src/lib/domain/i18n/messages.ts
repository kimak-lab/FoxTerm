/**
 * Translates what Go has written into a message. Go keeps writing English, for agents, logs, and other computers, so
 * the page finds the format that a message was made with, takes its arguments out, and puts them in the translation.
 *
 * A catalog has formats of Go as keys, such as "Cannot list the installed fonts: %w". A translation takes the same
 * arguments, in the same order, or with their number, such as %[2]s.
 */
export type Catalog = Record<string, string>;

/** The places of a format that take an argument, and "%%". */
export const VERB = /%(?:\[(\d+)\])?([sdqvwT%])/g;

interface Pattern {
	match: RegExp;
	verbs: string[];
	translation: string;
	/** How much of the format is text, not arguments. */
	weight: number;
}

const compiled = new WeakMap<Catalog, Pattern[]>();

const literal = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

function compile(catalog: Catalog): Pattern[] {
	const known = compiled.get(catalog);
	if (known) return known;
	const patterns: Pattern[] = [];
	for (const [format, translation] of Object.entries(catalog)) {
		const verbs: string[] = [];
		let source = '';
		let weight = 0;
		let end = 0;
		for (const m of format.matchAll(VERB)) {
			const text = format.slice(end, m.index);
			source += literal(text);
			weight += text.length;
			end = m.index + m[0].length;
			if (m[2] === '%') {
				source += '%';
				continue;
			}
			verbs.push(m[2]);
			source += m[2] === 'd' ? '(-?\\d+)' : m[2] === 'q' ? '("(?:[^"\\\\]|\\\\.)*")' : '([\\s\\S]*?)';
		}
		const rest = format.slice(end);
		source += literal(rest);
		weight += rest.length;
		// Without arguments, "%%" still shows as "%".
		if (verbs.length || format.includes('%%')) patterns.push({ match: new RegExp(`^${source}$`), verbs, translation, weight });
	}
	// The one that says the most comes first.
	patterns.sort((a, b) => b.weight - a.weight);
	compiled.set(catalog, patterns);
	return patterns;
}

/** The translation of a message that the catalog has, or undefined. */
function find(message: string, catalog: Catalog): string | undefined {
	if (Object.hasOwn(catalog, message)) return catalog[message].replaceAll('%%', '%');
	for (const { match, verbs, translation } of compile(catalog)) {
		const m = match.exec(message);
		if (!m) continue;
		// An argument can be another message, such as the error that was wrapped. A name or a path stays, because the
		// catalog does not have it.
		const args = m.slice(1).map((arg, i) => (verbs[i] === 's' || verbs[i] === 'v' || verbs[i] === 'w' ? translate(arg, catalog) : arg));
		let next = 0;
		return translation.replace(VERB, (_, number, verb) => (verb === '%' ? '%' : (args[number ? number - 1 : next++] ?? '')));
	}
}

/** The message in the language of the catalog, or as it is where that is not known. */
export function translate(message: string, catalog: Catalog): string {
	const found = find(message, catalog);
	if (found !== undefined) return found;
	// Several errors at once are one line each.
	if (message.includes('\n')) return message.split('\n').map((line) => translate(line, catalog)).join('\n');
	// An error often says where it happened, and then what: "name: what".
	for (let i = message.indexOf(': '); i >= 0; i = message.indexOf(': ', i + 1)) {
		const rest = find(message.slice(i + 2), catalog);
		if (rest !== undefined) return message.slice(0, i + 2) + rest;
	}
	return message;
}
