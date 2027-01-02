import { EditorSelection, EditorState, Text } from '@codemirror/state';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { languageFor } from '../src/lib/infra/languages.ts';
import {
	canColor,
	codePoint,
	cutShort,
	HIDDEN_CHARS,
	keptLine,
	lineHunks,
	notesOf,
	shownOf,
	sizeText,
	stillRevealed,
	textChanges,
	textLines
} from '../src/lib/domain/viewer.ts';
import { work } from './work.mjs';

const read = (facts) => ({ text: '', size: 0, truncated: false, binary: false, replaced: false, secret: false, linkedTo: '', ...facts });
const marked = (text) => [...text.matchAll(HIDDEN_CHARS)].map((m) => codePoint(m[0].codePointAt(0)));

test('the language follows the name of the file', () => {
	const names = {
		'src/cart.ts': 'TypeScript',
		'a/b/App.tsx': 'TSX',
		'main.go': 'Go',
		'lib.rs': 'Rust',
		'run.py': 'Python',
		'page.svelte': 'Svelte',
		'package.json': 'JSON',
		'docs/README.md': 'Markdown',
		'README.MD': 'Markdown',
		'deploy.yaml': 'YAML',
		'start.sh': 'Shell',
		Dockerfile: 'Dockerfile',
		'style.css': 'CSS'
	};
	for (const [path, name] of Object.entries(names)) assert.equal(languageFor(path)?.name, name, path);
	for (const path of ['LICENSE', '.env', 'data.unknown', 'x.ts/plain']) assert.equal(languageFor(path), null, path);
});

test('a file with a secret name is covered until the user asks to see it', () => {
	const unread = read({ secret: true, size: 20 });
	assert.equal(shownOf(unread, false), 'covered');
	assert.equal(shownOf(read({ secret: true, text: 'KEY=1' }), false), 'covered');
	assert.equal(shownOf(read({ secret: true, text: 'KEY=1' }), true), 'text');
	assert.equal(shownOf(read({ secret: true, binary: true }), true), 'binary');
	assert.equal(shownOf(read({ secret: true }), true), 'empty');
});

test('binary and empty files have no text to show', () => {
	assert.equal(shownOf(read({ binary: true }), false), 'binary');
	assert.equal(shownOf(read({}), false), 'empty');
	assert.equal(shownOf(read({ text: '\n' }), false), 'text');
});

test('the notes say when only a part is shown, or not all of it as it is', () => {
	assert.deepEqual(notesOf(read({ text: 'a' })), []);
	assert.deepEqual(notesOf(read({ truncated: true, size: 3 * 2 ** 30 })), [
		'Only the first 2 MB of this file are shown. The whole file has 3 GB.'
	]);
	assert.equal(notesOf(read({ replaced: true, truncated: true, size: 5 * 2 ** 20 })).length, 2);
	assert.equal(sizeText(1), '1 byte');
	assert.equal(sizeText(1023), '1023 bytes');
	assert.equal(sizeText(2560), '2.5 KB');
	assert.equal(sizeText(20 * 2 ** 20), '20 MB');
});

test('lines end with a line feed, and a lone carriage return stays to be marked', () => {
	assert.deepEqual(textLines('a\r\nb\nc'), ['a', 'b', 'c']);
	assert.deepEqual(textLines('a\rb\n'), ['a\rb', '']);
	assert.deepEqual(marked('a\rb'), ['U+000D']);
});

test('a text with a very long line is not colored', () => {
	assert.equal(canColor(['a', 'b'.repeat(20_000)]), true);
	assert.equal(canColor(['a', 'b'.repeat(20_001)]), false);
});

test('characters that set the direction of text, and ones that cannot be seen, are marked', () => {
	const direction = [0x061c, 0x200e, 0x200f, 0x202a, 0x202b, 0x202c, 0x202d, 0x202e, 0x2066, 0x2067, 0x2068, 0x2069];
	const unseen = [0x00, 0x1b, 0x7f, 0x85, 0xa0, 0xad, 0x180e, 0x200b, 0x200c, 0x200d, 0x2028, 0x2029, 0x2060, 0x2064];
	const more = [0x115f, 0x2800, 0x3000, 0x3164, 0xfe00, 0xfe0f, 0xfeff, 0xfffa, 0xe0041, 0xe0100];
	for (const code of [...direction, ...unseen, ...more]) {
		assert.deepEqual(marked(`a${String.fromCodePoint(code)}b`), [codePoint(code)], codePoint(code));
	}
});

test('tabs, spaces, ordinary text, and emoji are not marked', () => {
	assert.deepEqual(marked('\tconst a = "é ü 漢 שלום";  '), []);
	// An emoji with a variation selector, a family, a flag, and a key.
	assert.deepEqual(marked('\u2764\uFE0F \u{1F468}\u200D\u{1F469}\u200D\u{1F467} \u{1F1EE}\u{1F1E9} 1\uFE0F\u20E3'), []);
	assert.deepEqual(marked('a\u200D\u{1F469}'), ['U+200D']);
	// Skin tones, a heart between two people, and a flag made with a selector and a joiner.
	assert.deepEqual(marked('\u{1F469}\u{1F3FD}\u200D\u{1F4BB} \u{1F469}\u200D\u2764\uFE0F\u200D\u{1F468} \u{1F3F3}\uFE0F\u200D\u{1F308}'), []);
	assert.deepEqual(marked('a\uFE0F \u{1F468}\u200Db'), ['U+FE0F', 'U+200D']);
});

/** The state of the editor after it took in the new text, as lib/editor.ts does it. */
function reload(before, after, selection) {
	const state = EditorState.create({ doc: Text.of(textLines(before)), selection });
	const changes = textChanges(state.doc.toJSON(), textLines(after)).map((c) => ({ ...c, insert: Text.of(c.insert.split('\n')) }));
	return state.update({ changes }).state;
}

const numbered = (from, to) => Array.from({ length: to - from }, (_, i) => `line ${from + i}`);

test('lines added above move a line down, and it is still the same line', () => {
	const before = numbered(0, 200);
	const after = [...numbered(1000, 1050), ...before];
	const hunks = lineHunks(before, after);
	assert.deepEqual(hunks, [{ fromA: 0, toA: 0, fromB: 0, toB: 50 }]);
	assert.equal(keptLine(hunks, 0), 50);
	assert.equal(keptLine(hunks, 120), 170);
	// Right above the line, too.
	const middle = lineHunks(before, [...before.slice(0, 120), 'new', ...before.slice(120)]);
	assert.equal(keptLine(middle, 119), 119);
	assert.equal(keptLine(middle, 120), 121);
});

test('a selection stays on its text when lines around it change', () => {
	const before = numbered(0, 100);
	const after = [...numbered(1000, 1050), ...before.slice(0, 10), 'changed', ...before.slice(11, 90), 'the end'];
	const at = before.slice(0, 40).join('\n').length + 1;
	const state = reload(before.join('\n'), after.join('\n'), EditorSelection.single(at, at + 'line 40'.length));
	const { from, to } = state.selection.main;
	assert.equal(state.sliceDoc(from, to), 'line 40');
	// Also in a line of which only another part changed.
	const edited = reload('a\nconst total = 1\nb', 'a\nconst total = 2\nb', EditorSelection.single(8, 13));
	assert.equal(edited.sliceDoc(edited.selection.main.from, edited.selection.main.to), 'total');
});

test('changes at both ends leave the lines in between alone', () => {
	const before = numbered(0, 1000);
	const after = ['first', ...before.slice(1, -1), 'last'];
	assert.deepEqual(lineHunks(before, after), [
		{ fromA: 0, toA: 1, fromB: 0, toB: 1 },
		{ fromA: 999, toA: 1000, fromB: 999, toB: 1000 }
	]);
	assert.equal(keptLine(lineHunks(before, after), 0), undefined);
	assert.equal(keptLine(lineHunks(before, after), 500), 500);
});

test('the same content, also with other line ends, is no change', () => {
	assert.deepEqual(lineHunks(textLines('a\nb\n'), textLines('a\r\nb\r\n')), []);
	assert.deepEqual(textChanges(['a', 'b'], ['a', 'b']), []);
});

test('the changes make exactly the new text, whatever it is', () => {
	// The same numbers every run.
	let seed = 1;
	const random = (n) => (seed = (seed * 48271) % 2147483647) % n;
	const pool = ['', '}', 'a', 'b', 'ab', 'x\ry', '\u{1F600}', '\u{1F601}', '\u{1F600}a', 'return', '  return;'];
	const make = () => Array.from({ length: random(12) }, () => pool[random(pool.length)]).join(random(2) ? '\n' : '\r\n');
	for (let i = 0; i < 5000; i++) {
		const [before, after] = [make(), make()];
		assert.deepEqual(reload(before, after).doc.toJSON(), textLines(after), JSON.stringify([before, after]));
		for (const { from, to, insert } of textChanges(textLines(before), textLines(after))) {
			const text = textLines(before).join('\n');
			// No half of a character is left over.
			for (const piece of [text.slice(0, from), text.slice(to), insert]) assert.ok(piece.isWellFormed(), JSON.stringify([before, after]));
		}
	}
});

test('a large file is compared fast', () => {
	const before = numbered(0, 100_000);
	const after = before.map((line, i) => (i % 1000 ? line : `${line} changed`));
	const worked = work();
	assert.equal(lineHunks(before, after).length, 100);
	textChanges(before, after);
	const took = worked();
	assert.ok(took < 2000, `${took} ms`);
});

test('a text that is only the start of the old one may be only partly written', () => {
	assert.equal(cutShort('one\ntwo\n', ''), true);
	assert.equal(cutShort('one\ntwo\n', 'one\n'), true);
	assert.equal(cutShort('one\ntwo\n', 'one\ntwo\n'), false);
	assert.equal(cutShort('one\ntwo\n', 'two\n'), false);
	assert.equal(cutShort('', ''), false);
});

test('"Show" holds for the file that was asked for, not for another one at its path', () => {
	// A plain file that is written again, also by putting another in its place.
	assert.equal(stillRevealed('', read({ secret: true, text: 'NEW=1' }), false), true);
	// Replaced by a link, or the link now leads elsewhere.
	assert.equal(stillRevealed('', read({ secret: true, linkedTo: 'keys/id_rsa' }), false), false);
	assert.equal(stillRevealed('env/dev.env', read({ secret: true, linkedTo: 'env/prod.env' }), false), false);
	assert.equal(stillRevealed('env/dev.env', read({ secret: true, linkedTo: 'env/dev.env' }), false), true);
	// It was gone for a while, so it is another file.
	assert.equal(stillRevealed('', read({ secret: true }), true), false);
});
