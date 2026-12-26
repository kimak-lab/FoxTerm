/**
 * Finding a file of a project by a few letters of its name or path. Letter case does not count, and
 * "\" is the same as "/", as paths are typed on Windows.
 */

export interface Candidate {
	path: string;
	/** The path as it is compared. */
	text: string;
	/** Where the name of the file starts in the text. */
	name: number;
}

export interface Matches {
	/** The best matches first. */
	paths: string[];
	/** How many files match, which can be more than are in paths. */
	total: number;
}

const comparable = (s: string) => s.toLowerCase().replaceAll('\\', '/');

/** Prepares the paths once, so that every key that is typed takes less time. */
export function prepare(paths: readonly string[]): Candidate[] {
	return paths.map((path) => {
		const text = comparable(path);
		return { path, text, name: text.lastIndexOf('/') + 1 };
	});
}

const lower = (c: string) => c !== c.toUpperCase();
const upper = (c: string) => c !== c.toLowerCase();

/** Whether a word of a name starts at this place of the path. */
function startsWord({ path, text }: Candidate, at: number): boolean {
	if (at === 0 || '/\\_-. '.includes(text[at - 1])) return true;
	// The letters are those of the path as it is written, unless their number changed.
	return path.length === text.length && upper(path[at]) && lower(path[at - 1]);
}

/**
 * How well the letters of the word match, in this order but apart from each other, from the place
 * from on. It is undefined if they do not all occur.
 */
function scattered(c: Candidate, word: string, from: number): number | undefined {
	const { text } = c;
	let end = from - 1;
	for (let i = 0; i < word.length; i++) {
		end = text.indexOf(word[i], end + 1);
		if (end < 0) return;
	}
	// From the end back, for the shortest part of the path that has them.
	let start = end + 1;
	for (let i = word.length - 1; i >= 0; i--) start = text.lastIndexOf(word[i], start - 1);

	let score = 0;
	let at = start - 1;
	for (let i = 0; i < word.length; i++) {
		const next = text.indexOf(word[i], at + 1);
		if (startsWord(c, next)) score += 8;
		if (i > 0) score += next === at + 1 ? 5 : -Math.min(next - at - 1, 5);
		at = next;
	}
	return Math.min(Math.max(score, -499), 499);
}

/** How well one word matches. Higher kinds of matches beat lower ones, whatever their letters. */
function scoreWord(c: Candidate, word: string): number | undefined {
	const { text, name } = c;
	const inName = text.indexOf(word, name);
	if (inName === name) return text.length - name === word.length ? 6000 : 5000;
	const at = inName >= 0 ? inName : text.indexOf(word);
	if (at >= 0) return (inName >= 0 ? 4000 : 3000) + (startsWord(c, at) ? 8 : 0);
	const scatteredInName = scattered(c, word, name);
	if (scatteredInName !== undefined) return 2000 + scatteredInName;
	const anywhere = scattered(c, word, 0);
	if (anywhere !== undefined) return 1000 + anywhere;
}

/**
 * The files that match the query, at most max of them. Each word of the query has to match. Without
 * a query, these are the first files.
 */
export function findFiles(candidates: readonly Candidate[], query: string, max: number): Matches {
	const words = comparable(query)
		.split(/\s+/)
		.map((word) => word.replace(/^\.\//, ''))
		.filter(Boolean);
	if (!words.length) return { paths: candidates.slice(0, max).map((c) => c.path), total: candidates.length };

	const found: { c: Candidate; score: number }[] = [];
	next: for (const c of candidates) {
		let score = 0;
		for (const word of words) {
			const s = scoreWord(c, word);
			if (s === undefined) continue next;
			score += s;
		}
		found.push({ c, score });
	}
	// Of equal matches, the shorter path first.
	found.sort((a, b) => b.score - a.score || a.c.text.length - b.c.text.length || (a.c.path < b.c.path ? -1 : 1));
	return { paths: found.slice(0, max).map((m) => m.c.path), total: found.length };
}
