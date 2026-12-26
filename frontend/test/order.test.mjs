import assert from 'node:assert/strict';
import { test } from 'node:test';
import { drop, hit, place, step, togglePin } from '../src/lib/domain/order.ts';

/** Reads "*a b": the project a, which is pinned, and b. */
const list = (text) => text.split(' ').filter(Boolean).map((n) => ({ id: n.replace('*', ''), pinned: n[0] === '*' }));
const text = (items) => items.map((p) => (p.pinned ? '*' : '') + p.id).join(' ');
/** The order after a move, or undefined if there is nothing to move. */
const moved = (from, id, to) => to && text(place(list(from), id, to));

test('a project goes before another one of its group, or to the end of the group', () => {
	assert.equal(moved('*a *b c d', 'd', { before: 'c', pinned: false }), '*a *b d c');
	assert.equal(moved('*a *b c d', 'd', { before: 'a', pinned: true }), '*d *a *b c');
	assert.equal(moved('*a *b c d', 'd', { before: '', pinned: true }), '*a *b *d c');
	assert.equal(moved('*a *b c d', 'a', { before: '', pinned: false }), '*b c d a');
	assert.equal(moved('*a *b c d', 'd', { before: 'c', pinned: true }), '*a *b *d c');
	assert.equal(moved('*a *b c d', 'c', { before: 'gone', pinned: false }), '*a *b d c');
	assert.equal(moved('a b', 'gone', { before: 'a', pinned: true }), 'a b');
});

test('dropping next to a project joins its group', () => {
	const at = (from, id, over, after) => moved(from, id, drop(list(from), id, over, after));
	assert.equal(at('a b c', 'c', 'a', false), 'c a b');
	assert.equal(at('a b c', 'a', 'c', true), 'b c a');
	assert.equal(at('a b c', 'a', 'b', true), 'b a c');
	// The two sides of the line between the groups are different places.
	assert.equal(at('*a *b c d', 'd', 'b', true), '*a *b *d c');
	assert.equal(at('*a *b c d', 'a', 'c', false), '*b a c d');
	assert.equal(at('*a b', 'b', 'a', true), '*a *b');
	assert.equal(at('*a b', 'a', 'b', false), 'a b');
});

test('dropping a project where it already is changes nothing', () => {
	for (const [id, over, after] of [['b', 'b', true], ['b', 'a', true], ['b', 'c', false], ['c', 'b', true], ['a', 'gone', true], ['gone', 'a', true]])
		assert.equal(drop(list('a b c'), id, over, after), undefined, `${id} ${over} ${after}`);
});

test('steps stay in the group', () => {
	const by = (from, id, n) => moved(from, id, step(list(from), id, n));
	assert.equal(by('*a *b c d', 'b', -1), '*b *a c d');
	assert.equal(by('*a *b c d', 'c', 1), '*a *b d c');
	assert.equal(by('*a *b c d', 'a', 1), '*b *a c d');
	assert.equal(by('*a *b c d', 'd', -1), '*a *b d c');
	for (const [id, n] of [['a', -1], ['b', 1], ['c', -1], ['d', 1], ['gone', 1], ['gone', -1]])
		assert.equal(step(list('*a *b c d'), id, n), undefined, `${id} ${n}`);
});

test('pinning goes to the end of the pinned projects, unpinning to the start of the others', () => {
	const toggled = (from, id) => moved(from, id, togglePin(list(from), id));
	assert.equal(toggled('*a b c', 'c'), '*a *c b');
	assert.equal(toggled('*a *b c', 'a'), '*b a c');
	assert.equal(toggled('a', 'a'), '*a');
	assert.equal(toggled('*a', 'a'), 'a');
	assert.equal(togglePin(list('a'), 'gone'), undefined);
});

test('no project is lost and pinned projects stay first', () => {
	for (const from of ['a b c d', '*a b c d', '*a *b c d', '*a *b *c *d']) {
		const items = list(from);
		const places = items.flatMap((p) =>
			items.flatMap((o) => [drop(items, p.id, o.id, false), drop(items, p.id, o.id, true)]).concat(step(items, p.id, 1), step(items, p.id, -1), togglePin(items, p.id)).map((to) => [p.id, to])
		);
		for (const [id, to] of places) {
			if (!to) continue;
			const out = place(items, id, to);
			assert.notEqual(text(out), from);
			assert.deepEqual(out.map((p) => p.id).sort(), ['a', 'b', 'c', 'd']);
			assert.ok(out.every((p, i) => !p.pinned || out.slice(0, i).every((q) => q.pinned)), text(out));
		}
		assert.equal(text(items), from);
	}
});

test('the nearest row is hit, in its upper or lower half', () => {
	const rows = [{ id: 'a', top: 10, bottom: 30 }, { id: 'b', top: 40, bottom: 100 }];
	for (const [y, over, after] of [[0, 'a', false], [19, 'a', false], [20, 'a', true], [35, 'b', false], [70, 'b', true], [500, 'b', true]])
		assert.deepEqual(hit(rows, y), { over, after }, String(y));
	assert.equal(hit([], 5), undefined);
});
