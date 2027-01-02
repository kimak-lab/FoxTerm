import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import test from 'node:test';
import {
	dropped, eventText, filters, firstColumns, imageOf, imagesIn, imageText, issueKey, keyFor, LABEL_COLORS, matches, memberName, membersOf, moved, moveRequest, nextColor, noFilter, overdue, step, withoutImage
} from '../src/lib/domain/board.ts';
import { id } from '../src/lib/domain/i18n/id/index.ts';
import { useLocale } from '../src/lib/domain/i18n/index.ts';

const columns = [{ id: 'todo', name: 'To do', kind: 'todo' }, { id: 'doing', name: 'In progress', kind: 'doing' }, { id: 'done', name: 'Done', kind: 'done' }];
const card = (id, column = 'todo', more = {}) => ({ id, column, kind: 'task', assignee: '', assigneeName: '', epic: '', labels: [], done: column === 'done', ...more });
const cards = [card('a'), card('b'), card('c', 'doing'), card('d'), card('e', 'doing')];
const show = (list) => list.map((c) => `${c.id}:${c.column}`).join(' ');

test('a moved card is shown where the server will put it', () => {
	assert.equal(show(moved(cards, { ids: ['a'], to: 'doing', before: 'e' }, columns)), 'b:todo c:doing d:todo a:doing e:doing');
	assert.equal(show(moved(cards, { ids: ['e', 'a'], to: 'todo', after: 'b' }, columns)), 'b:todo e:todo a:todo c:doing d:todo');
	// Without another card, they keep their places.
	assert.equal(show(moved(cards, { ids: ['b'], to: 'done' }, columns)), 'a:todo b:done c:doing d:todo e:doing');
	assert.equal(moved(cards, { ids: ['b'], to: 'done' }, columns)[1].done, true);
	assert.equal(moved([card('x', 'done')], { ids: ['x'], to: 'todo' }, columns)[0].done, false);
	// One that is not there anymore changes nothing.
	assert.equal(show(moved(cards, { ids: ['gone'], to: 'done', before: 'also' }, columns)), show(cards));
	// An epic is in no column.
	assert.equal(moved([card('x', '', { kind: 'epic' })], { ids: ['x'], to: 'todo' }, columns)[0].column, '');
	assert.equal(cards[0].column, 'todo', 'the cards themselves stay as they are');
});

test('a dropped card goes before another one, or to the end', () => {
	const todo = cards.filter((c) => c.column === 'todo');
	assert.deepEqual(dropped(todo, ['c'], 'todo', 'b'), { ids: ['c'], to: 'todo', before: 'b' });
	assert.deepEqual(dropped(todo, ['c'], 'todo', undefined), { ids: ['c'], to: 'todo', after: 'd' });
	assert.deepEqual(dropped([], ['c'], 'done', undefined), { ids: ['c'], to: 'done' });
	// Its own place is no move, whether it is before itself or before the next one.
	assert.equal(dropped(todo, ['a'], 'todo', 'b'), undefined);
	assert.equal(dropped(todo, ['a'], 'todo', 'a'), undefined);
	assert.equal(dropped(todo, ['d'], 'todo', undefined), undefined);
	assert.deepEqual(dropped(todo, ['a'], 'todo', undefined), { ids: ['a'], to: 'todo', after: 'd' });
	// Several at once, dropped before one of them.
	assert.deepEqual(dropped(todo, ['a', 'b'], 'todo', 'b'), { ids: ['a', 'b'], to: 'todo', before: 'd' });
	assert.deepEqual(dropped(todo, ['b', 'd'], 'todo', 'd'), { ids: ['b', 'd'], to: 'todo', after: 'a' });
});

test('a card goes up and down in its column', () => {
	const todo = cards.filter((c) => c.column === 'todo');
	assert.deepEqual(step(todo, 'd', 'up'), { ids: ['d'], to: '', before: 'b' });
	assert.deepEqual(step(todo, 'd', 'top'), { ids: ['d'], to: '', before: 'a' });
	assert.deepEqual(step(todo, 'a', 'down'), { ids: ['a'], to: '', after: 'b' });
	assert.deepEqual(step(todo, 'a', 'bottom'), { ids: ['a'], to: '', after: 'd' });
	assert.equal(step(todo, 'a', 'up'), undefined);
	assert.equal(step(todo, 'd', 'bottom'), undefined);
	assert.equal(step(todo, 'gone', 'up'), undefined);
});

test('a move says where each card was', () => {
	assert.deepEqual(moveRequest(cards, { ids: ['a', 'c'], to: 'done', before: 'e', after: 'x' }), { issues: [{ id: 'a', from: 'todo' }, { id: 'c', from: 'doing' }], to: 'done', before: 'e', after: '' });
});

test('a filter needs one of each part', () => {
	const c = card('a', 'todo', { assignee: 'rani', labels: ['x', 'y'], kind: 'bug' });
	const f = (more) => ({ ...noFilter(), ...more });
	assert.equal(filters(noFilter()), false);
	assert.equal(matches(c, noFilter()), true);
	assert.equal(matches(c, f({ people: ['budi', 'rani'] })), true);
	assert.equal(matches(c, f({ people: [''] })), false);
	assert.equal(matches(card('b'), f({ people: [''], epics: [''] })), true);
	assert.equal(matches(c, f({ people: ['rani'], kinds: ['story'] })), false);
	assert.equal(matches(c, f({ labels: ['y', 'z'] })), true);
	assert.equal(matches(card('b'), f({ labels: ['y'] })), false);
});

test('somebody who has left still has their issues', () => {
	const list = [{ id: 'm1', person: 'rani', name: 'Rani', email: 'rani@example.com' }, { id: 'm2', person: 'budi', name: '', email: 'budi@example.com' }];
	const has = [card('a', 'todo', { assignee: 'dewi', assigneeName: 'Dewi' }), card('b', 'todo', { assignee: 'rani', assigneeName: 'Rani' })];
	assert.deepEqual(membersOf(list, has).map(memberName), ['Rani', 'budi@example.com', 'Dewi (left)']);
	// Without the server, nobody knows who has left.
	assert.deepEqual(membersOf(undefined, has).map(memberName), ['Dewi', 'Rani']);
	// An older server does not say who the members are.
	assert.deepEqual(membersOf([{ id: 'm1', name: 'Rani' }], has).map(memberName), ['Dewi', 'Rani']);
});

test('a board gets a key from its name', () => {
	assert.equal(keyFor('Shop'), 'SHOP');
	assert.equal(keyFor('Online shop'), 'OS');
	assert.equal(keyFor('Kafé Éclair'), 'KE');
	assert.equal(keyFor('Shop', ['SHOP']), 'SHO');
	for (const name of ['', '1', 'X', '日本']) assert.equal(keyFor(name), '', name);
	assert.equal(issueKey({ key: 'SHOP' }, { number: 12 }), 'SHOP-12');
	assert.equal(firstColumns().length, 4);
});

test('a new label has the color that is used least', () => {
	const colors = Object.keys(LABEL_COLORS);
	assert.equal(nextColor([]), colors[0]);
	assert.equal(nextColor(colors.slice(0, 3).map((color) => ({ color }))), colors[3]);
});

test('images are found in a text, and taken out of it', () => {
	const [a, b] = ['A'.repeat(26), 'B'.repeat(26)];
	const text = `One\n\n${imageText({ id: a, name: 'a [b] *c*' })}\n\n${imageText({ id: b, name: '' })} and ![x](image:${a}) ![y](https://example.com/y.png)`;
	assert.deepEqual(imagesIn(text), [{ id: a, name: 'a [b] *c*' }, { id: b, name: '' }]);
	assert.equal(withoutImage(`One\n![x](image:${a})\nTwo`, a), 'One\nTwo');
	assert.equal(withoutImage(`One ![x](image:${a}) Two`, a), 'One  Two');
	assert.equal(withoutImage(`One\n![x](image:${a})`, b), `One\n![x](image:${a})`);
	assert.equal(imageOf(`image:${a}`), a);
	for (const bad of ['image:', `image:${a}x`, 'image:../../x', `data:${a}`, `IMAGE:${a}`]) assert.equal(imageOf(bad), undefined, bad);
});

test('a due date is over on the next day', () => {
	const now = new Date(2027, 0, 31, 23, 59);
	assert.equal(overdue('2027-01-31', now), false);
	assert.equal(overdue('2027-01-30', now), true);
	assert.equal(overdue('', now), false);
});

test('the history is told in words, in both languages', () => {
	const event = (part, old = '', now = '') => eventText({ part, old, new: now });
	assert.equal(event('column', 'To do', 'Done'), 'moved it from To do to Done');
	assert.equal(event('assignee', 'Rani'), 'unassigned Rani');
	assert.equal(event('priority', 'medium', 'high'), 'set the priority to High');
	assert.equal(event('something-new'), 'something-new');
	useLocale(() => 'id');
	assert.equal(event('priority', 'medium', 'high'), 'mengubah prioritas menjadi Tinggi');
	useLocale(() => 'en');
});

const sources = [
	...readdirSync(new URL('../src/lib/components/board/', import.meta.url)).map((name) => `components/board/${name}`),
	'state/board.svelte.ts',
	'state/issue.svelte.ts'
].map((name) => readFileSync(new URL(`../src/lib/${name}`, import.meta.url), 'utf8'));

/** The texts at the places that a pattern finds, which has all of the place as its first group. */
const textsAt = (pattern) => [
	...new Set(sources.flatMap((s) => [...s.matchAll(pattern)].flatMap((m) => [...m[1].matchAll(/(?<![\w.])tn?\(|'((?:\\.|[^'\\])*)'/g)].map((k) => k[1]?.replaceAll("\\'", "'")).filter((k) => k in id))))
];

test('the page says little', () => {
	const words = (text) => text.replace(/\|\w+$/, '').split(/\s+/).filter((w) => /[\p{L}\p{N}]/u.test(w)).length;
	const sentences = (text) => text.split(/[.?!](?:\s|$)/).filter(Boolean).length;
	const check = (name, keys, least, most, one) => {
		assert.ok(keys.length >= least, `only ${keys.length} ${name} found`);
		const long = keys.flatMap((k) => [k, id[k]]).filter((text) => words(text) > most || (one && sentences(text) > 1));
		assert.deepEqual(long, [], name);
	};
	const descriptions = [...textsAt(/<\w+\.Description[^>]*>([\s\S]*?)<\/\w+\.Description>/g), ...textsAt(/\bdescription: (.*)/g), ...textsAt(/@render empty\([^,]+?\), (.*)\)\}/g)];
	check('descriptions', descriptions, 12, 12, true);
	check('titles', [...textsAt(/<\w+\.Title[^>]*>([\s\S]*?)<\/\w+\.Title>/g), ...textsAt(/\btitle: (.*)/g), ...textsAt(/@render empty\((t\('[^']*')/g)], 12, 6, true);
	check('buttons', textsAt(/<(?:Button|InputGroup\.Button|\w+Menu\.Item|Tabs\.Trigger)\b[^]*?(?<!=)>((?:(?!<\/)[^])*?)<\/(?:Button|InputGroup\.Button|\w+Menu\.Item|Tabs\.Trigger)>/g), 25, 3, true);
});
