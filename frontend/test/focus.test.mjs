import assert from 'node:assert/strict';
import test from 'node:test';
import { focusOf, homeOf, keyOf, labelOf, outsideOf, shownIn, waitingBy } from '../src/lib/domain/focus.ts';
import { drop, place, step } from '../src/lib/domain/order.ts';

const acme = { account: 'a', org: '1', name: 'Acme', address: 'https://one.example.com' };
const globex = { account: 'a', org: '2', name: 'Globex', address: 'https://one.example.com' };
const twin = { account: 'b', org: '1', name: 'Acme', address: 'https://two.example.com' };
const homes = [
	{ account: 'a', org: '1', project: 'shop' },
	{ account: 'a', org: '2', project: 'docs' },
	{ account: 'a', org: '9', project: 'left' }
];

test('one organization is in focus whenever there are several', () => {
	assert.equal(focusOf([acme, globex], keyOf(globex)), globex);
	assert.equal(focusOf([acme, globex], ''), acme);
	assert.equal(focusOf([acme], keyOf(acme)), undefined);
	// The user was removed from it.
	assert.equal(focusOf([acme, twin], keyOf(globex)), acme);
	assert.equal(focusOf([], keyOf(acme)), undefined);
});

test('each project is in one organization, and none is lost', () => {
	const all = [acme, globex];
	const shown = (focus) => ['shop', 'docs', 'left', 'new'].filter((id) => shownIn(focus, homeOf(id, homes, all)));
	// One without a home, or of an organization that the user has left, belongs to the first.
	assert.deepEqual(shown(acme), ['shop', 'left', 'new']);
	assert.deepEqual(shown(globex), ['docs']);
	// Without several organizations nothing is hidden, and neither is what belongs to none.
	assert.deepEqual(shown(undefined), ['shop', 'docs', 'left', 'new']);
	assert.equal(shownIn(globex, undefined), true);
	// The same organization ID on another server is another organization.
	assert.equal(shownIn(twin, homeOf('shop', homes, [acme, twin])), false);
});

test('the server is only named to tell two apart', () => {
	assert.equal(labelOf(acme, [acme, globex]), 'Acme');
	assert.equal(labelOf(acme, [acme, twin]), 'Acme · one.example.com');
	assert.equal(labelOf(twin, [acme, twin]), 'Acme · two.example.com');
});

test('what waits is counted by organization', () => {
	const projects = [{ id: 'shop', n: 2 }, { id: 'docs', n: 0 }, { id: 'new', n: 4 }];
	const counts = waitingBy(projects, (id) => homeOf(id, homes, [acme, globex]), (p) => p.n);
	assert.deepEqual([...counts], [[keyOf(acme), 6]]);
});

test('arranging what is shown keeps the order of what is not', () => {
	const all = ['a', 'x', 'b', 'y', 'c', 'z'].map((id) => ({ id, pinned: false }));
	const hidden = (list) => list.map((p) => p.id).filter((id) => 'xyz'.includes(id)).join('');
	const visible = (list) => list.filter((p) => 'abc'.includes(p.id));
	const names = (list) => visible(list).map((p) => p.id).join('');
	const down = place(all, 'a', step(visible(all), 'a', 1));
	assert.equal(names(down), 'bac');
	const last = place(all, 'a', drop(visible(all), 'a', 'c', true));
	assert.equal(names(last), 'bca');
	const up = place(all, 'c', step(visible(all), 'c', -1));
	assert.equal(names(up), 'acb');
	for (const list of [down, last, up]) assert.equal(hidden(list), 'xyz');
});

test('only projects of other organizations can move to one', () => {
	const a = { account: 'x', org: 'a' };
	const b = { account: 'x', org: 'b' };
	const homes = [{ project: '2', ...b }];
	const home = (id) => homeOf(id, homes, [a, b]);
	const all = [{ id: '1' }, { id: '2' }];
	assert.deepEqual(outsideOf(all, a, home), [{ id: '2' }]);
	// One without any home belongs to the first.
	assert.deepEqual(outsideOf(all, b, home), [{ id: '1' }]);
});
