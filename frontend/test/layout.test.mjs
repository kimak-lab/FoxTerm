import assert from 'node:assert/strict';
import { test } from 'node:test';
import { carry, fit, keep, move, neighbour, rename, sideAt, swap } from '../src/lib/domain/layout.ts';

const names = (rows) => rows.map((r) => r.tiles.map((t) => t.name).join(' ')).join(' | ');
const sizes = (rows) => rows.map((r) => [Math.round(r.height), ...r.tiles.map((t) => Math.round(t.width))]);

test('new terminals fill two columns', () => {
	assert.equal(names(fit(null, [])), '');
	assert.equal(names(fit(null, ['a', 'b', 'c'])), 'a b | c');
	assert.deepEqual(sizes(fit(null, ['a', 'b', 'c'])), [[50, 50, 50], [50, 100]]);
});

test('renamed terminals keep their place', () => {
	const rows = [
		{ height: 70, tiles: [{ name: 'a', width: 30 }, { name: 'b', width: 70 }] },
		{ height: 30, tiles: [{ name: 'closed', width: 50 }, { name: 'c', width: 50 }] }
	];
	assert.equal(names(rename(rows, new Map([['a', 'b'], ['b', 'a']]))), 'b a | closed c');
	assert.equal(names(rename(rows, new Map([['a', 'closed']]))), 'closed b | c');
	assert.deepEqual(sizes(rename(rows, new Map([['a', 'x']]))), [[70, 30, 70], [30, 50, 50]]);
	assert.equal(names(rows), 'a b | closed c');
});

test('a saved layout is fitted to the terminals that exist', () => {
	const saved = [
		{ height: 70, tiles: [{ name: 'b', width: 30 }, { name: 'a', width: 70 }] },
		{ height: 30, tiles: [{ name: 'gone', width: 100 }] }
	];
	assert.equal(names(fit(saved, ['a', 'b', 'c'])), 'b a | c');
	assert.deepEqual(sizes(fit(saved, ['a', 'b'])), [[100, 30, 70]]);
	assert.deepEqual(sizes(fit(saved, ['a'])), [[100, 100]]);
	assert.equal(names(fit([{ height: 1, tiles: null }, ...saved, ...saved], ['a', 'b'])), 'b a');
	assert.equal(names(fit([{ height: 1, tiles: ['a', 'b', 'c'].map((name) => ({ name, width: 1 })) }], ['a', 'b', 'c'])), 'a b | c');
});

test('moving to a side of another terminal', () => {
	const rows = fit(null, ['a', 'b', 'c']);
	assert.equal(names(move(rows, 'c', 'a', 'top')), 'c | a b');
	assert.equal(names(move(rows, 'a', 'c', 'bottom')), 'b | c | a');
	assert.equal(names(move(rows, 'a', 'b', 'bottom')), 'b | a | c');
	assert.equal(names(move(rows, 'a', 'c', 'left')), 'b | a c');
	assert.equal(names(move(rows, 'a', 'b', 'right')), 'b a | c');
	assert.equal(names(move(rows, 'c', 'a', 'left')), 'c b | a', 'full row: swap');
	assert.equal(names(move(rows, 'a', 'a', 'top')), 'a b | c');
	assert.equal(names(rows), 'a b | c', 'the input is not modified');
});

test('sizes always add up to 100 and no terminal is lost', () => {
	const all = ['a', 'b', 'c', 'd', 'e'];
	for (const from of all) for (const to of all) for (const side of ['left', 'right', 'top', 'bottom']) {
		const out = move(fit(null, all), from, to, side);
		assert.deepEqual(out.flatMap((r) => r.tiles.map((t) => t.name)).sort(), all);
		assert.ok(Math.abs(out.reduce((n, r) => n + r.height, 0) - 100) < 1e-6);
		for (const r of out) assert.ok(r.tiles.length <= 2 && Math.abs(r.tiles.reduce((n, t) => n + t.width, 0) - 100) < 1e-6);
	}
});

test('swapping places does not change sizes', () => {
	const rows = [{ height: 100, tiles: [{ name: 'a', width: 30 }, { name: 'b', width: 70 }] }];
	assert.deepEqual(swap(rows, 'a', 'b')[0].tiles, [{ name: 'b', width: 30 }, { name: 'a', width: 70 }]);
	assert.equal(neighbour(rows, 'a', 1), 'b');
	assert.equal(neighbour(rows, 'a', -1), undefined);
});

// What a window of another computer shows: what it has kept, and else what comes with the project.
const shown = (kept, shared, terminals) => fit(kept['/p'] ?? shared, terminals);

test('a window that sees a project for the first time keeps its layout', () => {
	const first = [{ height: 100, tiles: [{ name: 'a', width: 30 }, { name: 'b', width: 70 }] }];
	const arranged = [{ height: 60, tiles: [{ name: 'b', width: 50 }] }, { height: 40, tiles: [{ name: 'a', width: 50 }] }];
	const rows = shown({}, first, ['a', 'b']);
	const kept = keep({}, '/p', rows);
	assert.equal(names(shown(kept, arranged, ['a', 'b'])), 'a b', 'arranged on the other computer');
	assert.deepEqual(sizes(shown(kept, arranged, ['a', 'b'])), [[100, 30, 70]]);
	rows[0].tiles[0].name = 'x';
	assert.equal(names(kept['/p']), 'a b', 'what is kept does not change with what was shown');

	assert.equal(keep(kept, '/p', shown({}, arranged, ['a', 'b'])), undefined, 'a layout that is kept stays');
	assert.equal(keep({}, '/p', []), undefined, 'a project without terminals has nothing to keep');
	const both = keep(kept, '/q', rows);
	assert.deepEqual(Object.keys(both), ['/p', '/q']);
});

test('terminals that others open or close appear and disappear in a kept layout', () => {
	const kept = keep({}, '/p', fit(null, ['a', 'b']));
	const arranged = [{ height: 100, tiles: [{ name: 'c', width: 50 }, { name: 'a', width: 50 }] }];
	assert.equal(names(shown(kept, arranged, ['a', 'b', 'c'])), 'a b | c');
	assert.equal(names(shown(kept, arranged, ['b', 'c'])), 'b c');
	assert.equal(names(shown(kept, arranged, [])), '');
});

test('a kept layout follows renamed terminals and a changed folder', () => {
	const kept = { '/p': fit(null, ['a', 'b', 'c']), '/q': fit(null, ['z']) };
	const renamed = carry(kept, '/p', '/p', new Map([['a', 'x']]));
	assert.equal(names(renamed['/p']), 'x b | c');
	assert.equal(names(renamed['/q']), 'z');
	const moved = carry(kept, '/p', '/new', new Map());
	assert.deepEqual(Object.keys(moved).sort(), ['/new', '/q']);
	assert.equal(names(moved['/new']), 'a b | c');
	assert.equal(carry(kept, '/p', '/p', new Map()), undefined);
	assert.equal(carry(kept, '/none', '/new', new Map([['a', 'x']])), undefined);
	assert.equal(names(kept['/p']), 'a b | c', 'the input is not modified');
});

test('the side of a tile is a quarter at the top or bottom, or a half', () => {
	const box = { left: 100, top: 50, width: 200, height: 400 };
	const at = (x, y) => sideAt(box, x, y);
	assert.equal(at(110, 60), 'top');
	assert.equal(at(290, 149), 'top');
	assert.equal(at(110, 150), 'left');
	assert.equal(at(199, 250), 'left');
	assert.equal(at(200, 250), 'right');
	assert.equal(at(290, 350), 'right');
	assert.equal(at(110, 351), 'bottom');
});
