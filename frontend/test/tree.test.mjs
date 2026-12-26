import assert from 'node:assert/strict';
import { test } from 'node:test';
import { nameParts, visibleName } from '../src/lib/domain/names.ts';
import { flatten, indexOf, keyAction, parentOf, scrollToRow, shownFolders, typeAhead, visibleRange } from '../src/lib/domain/tree.ts';

const dir = (name) => ({ name, dir: true });
const file = (name) => ({ name, dir: false });

const folders = new Map([
	['', { entries: [dir('src'), dir('test'), file('.env'), file('README.md'), file('z.txt')] }],
	['src', { entries: [dir('lib'), file('api.ts'), file('cart.ts')] }],
	['src/lib', { entries: [] }],
	['test', { entries: [file('cart.test.ts')], truncated: true }]
]);
const keys = (rows) => rows.map((r) => r.key);
const open = (...paths) => flatten(folders, new Set(paths));

test('rows keep the order of the listing, with the content of open folders under them', () => {
	assert.deepEqual(keys(open()), ['src', 'test', '.env', 'README.md', 'z.txt']);
	const rows = open('src', 'test');
	assert.deepEqual(keys(rows), ['src', 'src/lib', 'src/api.ts', 'src/cart.ts', 'test', 'test/cart.test.ts', 'test//truncated', '.env', 'README.md', 'z.txt']);
	assert.deepEqual(rows.map((r) => r.level), [1, 2, 2, 2, 1, 2, 2, 1, 1, 1]);
	assert.deepEqual([rows[0].expanded, rows[1].expanded, rows[2].position, rows[2].count], [true, false, 2, 3]);
});

test('an open folder inside a closed one is not shown', () => {
	assert.deepEqual(keys(open('src/lib')), ['src', 'test', '.env', 'README.md', 'z.txt']);
	assert.deepEqual(keys(open('src', 'src/lib')).slice(0, 3), ['src', 'src/lib', 'src/lib//empty']);
});

test('a folder says that it is loading, or why it cannot be read', () => {
	assert.equal(flatten(new Map(), new Set())[0].kind, 'loading');
	const rows = flatten(new Map([['', { entries: [dir('a'), dir('b')] }], ['b', { error: 'Cannot read: no' }]]), new Set(['a', 'b']));
	assert.deepEqual(keys(rows), ['a', 'a//loading', 'b', 'b//error']);
	assert.equal(rows[3].text, 'Cannot read: no');
});

test('the keyboard stays on its row, or goes to the folder around it', () => {
	const rows = open('src');
	assert.equal(indexOf(rows, 'src/cart.ts'), 3);
	assert.equal(indexOf(open(), 'src/cart.ts'), 0, 'its folder was closed');
	assert.equal(indexOf(open(), 'test/cart.test.ts'), 1);
	assert.equal(indexOf(rows, 'gone.txt'), 0, 'deleted');
	assert.equal(indexOf(rows, 'src//loading'), 0, 'loaded in the meantime');
	assert.equal(indexOf(rows, '//loading'), 0);
	assert.equal(indexOf(rows, ''), 0);
	assert.equal(parentOf('a/b/c'), 'a/b');
	assert.equal(parentOf('a'), '');
});

test('arrows move, open and close', () => {
	const rows = open('src');
	const at = (key, press) => keyAction(rows, indexOf(rows, key), press, 3);
	const move = (index) => ({ type: 'move', index });
	assert.deepEqual(at('src', 'ArrowUp'), move(0));
	assert.deepEqual(at('src', 'ArrowDown'), move(1));
	assert.deepEqual(at('z.txt', 'ArrowDown'), move(rows.length - 1));
	assert.deepEqual(at('src', 'End'), move(rows.length - 1));
	assert.deepEqual(at('z.txt', 'Home'), move(0));
	assert.deepEqual(at('src', 'PageDown'), move(3));
	assert.deepEqual(at('src/cart.ts', 'PageUp'), move(0));
	assert.deepEqual(at('test', 'ArrowRight'), { type: 'expand', path: 'test' });
	assert.deepEqual(at('src', 'ArrowRight'), move(1), 'into an open folder');
	assert.deepEqual(at('src', 'ArrowLeft'), { type: 'collapse', path: 'src' });
	assert.deepEqual(at('src/cart.ts', 'ArrowLeft'), move(0), 'to the folder around it');
	assert.equal(at('.env', 'ArrowLeft'), undefined);
	assert.equal(at('.env', 'ArrowRight'), undefined);
});

test('Enter and Space open a file, or open and close a folder', () => {
	const rows = open('src');
	for (const press of ['Enter', ' ']) {
		assert.deepEqual(keyAction(rows, indexOf(rows, 'src/api.ts'), press, 1), { type: 'open', path: 'src/api.ts' });
		assert.deepEqual(keyAction(rows, 0, press, 1), { type: 'collapse', path: 'src' });
		assert.deepEqual(keyAction(rows, indexOf(rows, 'test'), press, 1), { type: 'expand', path: 'test' });
	}
	const failed = flatten(new Map([['', { error: 'no' }]]), new Set());
	assert.deepEqual(keyAction(failed, 0, 'Enter', 1), { type: 'retry', path: '' });
	assert.equal(keyAction(flatten(new Map(), new Set()), 0, 'Enter', 1), undefined);
	assert.equal(keyAction([], 0, 'Enter', 1), undefined);
});

test('typing goes to the next name that starts like that', () => {
	const rows = open('src');
	const at = (key, text) => rows[typeAhead(rows, indexOf(rows, key), text)]?.key;
	assert.equal(at('src', 'c'), 'src/cart.ts');
	assert.equal(at('src/cart.ts', 'r'), 'README.md', 'letter case does not matter');
	assert.equal(at('README.md', 's'), 'src', 'from the start again');
	assert.equal(at('src/cart.ts', 'ca'), 'src/cart.ts', 'a longer text keeps the row');
	assert.equal(at('src', 'nothing'), undefined);
});

test('only the rows around the ones on screen are drawn', () => {
	assert.deepEqual(visibleRange(0, 240, 24, 5000, 0), [0, 10]);
	assert.deepEqual(visibleRange(2400, 240, 24, 5000, 2), [98, 112]);
	assert.deepEqual(visibleRange(119_760, 240, 24, 5000, 2), [4988, 5000]);
	assert.deepEqual(visibleRange(2400, 240, 24, 3), [3, 3], 'the list has just become shorter');
	assert.equal(scrollToRow(0, 240, 24, 3), 0);
	assert.equal(scrollToRow(0, 240, 24, 20), 264);
	assert.equal(scrollToRow(480, 240, 24, 2), 48);
});

test('characters that cannot be seen are marked in names', () => {
	const marks = (name) => nameParts(name).filter((p) => p.mark).map((p) => p.text);
	for (const name of ['cart.ts', 'a b.txt', 'résumé.md', 'ملف.txt', '日本.go', '<img src=x onerror=alert(1)>', '👩‍💻.md', '❤️.txt', '👍🏽‍👍.txt', '👨‍👩‍👧.txt', '👁️.md', '🏳️‍🌈', '1️⃣.txt'])
		assert.deepEqual(marks(name), [], name);
	assert.deepEqual(marks('photo\u202Egpj.exe'), ['U+202E']);
	assert.deepEqual(marks('a\u200Bb\u2066c\u2069\uFEFF'), ['U+200B', 'U+2066', 'U+2069', 'U+FEFF']);
	assert.deepEqual(marks('a\nb\tc\u007F\u0085\u2028'), ['U+000A', 'U+0009', 'U+007F', 'U+0085', 'U+2028']);
	assert.deepEqual(marks('a\u00A0b\u3000c\u3164d\u2800e'), ['U+00A0', 'U+3000', 'U+3164', 'U+2800']);
	assert.deepEqual(marks('a\u200Db\uFE0F'), ['U+200D', 'U+FE0F'], 'not part of an emoji');
	assert.deepEqual(marks('\u{E0041}x'), ['U+E0041'], 'tag characters can hide text');
	assert.deepEqual(marks('  .env '), ['U+0020', 'U+0020', 'U+0020']);
	assert.deepEqual(nameParts('a\u202Eb'), [
		{ text: 'a', mark: false },
		{ text: 'U+202E', mark: true },
		{ text: 'b', mark: false }
	]);
	assert.equal(visibleName('src/a\u202Eb .ts '), 'src/a⟨U+202E⟩b .ts⟨U+0020⟩');
});

test('only the folders on screen are watched', () => {
	assert.deepEqual(shownFolders(new Set()), ['']);
	// "b/c" and what is in it are open, but "b" is closed.
	assert.deepEqual(shownFolders(new Set(['a/b/c', 'a', 'a-b', 'a/b', 'b/c', 'b/c/d'])), ['', 'a', 'a-b', 'a/b', 'a/b/c']);
});
