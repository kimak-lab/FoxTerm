import assert from 'node:assert/strict';
import test from 'node:test';
import { atTerminal, COLORS, colorOf, initials, inProject, nameOf, others, typingText, whereabouts } from '../src/lib/domain/people.ts';

const person = (device, fields = {}) => ({ id: device, person: { id: 'owner' }, device, ...fields });

test('a person has their own name, or else the name of the device', () => {
	assert.equal(nameOf(person('Laptop')), 'Laptop');
	assert.equal(nameOf(person('Laptop', { person: { id: 'rani', name: 'Rani' } })), 'Rani');
});

test('initials come from the first two words', () => {
	for (const [name, want] of [
		['Laptop', 'L'],
		['rani-macbook', 'RM'],
		["Rani's laptop of the office", 'RS'],
		['desktop_2', 'D2'],
		['<img src=x>', 'IS'],
		['😀 phone', 'P'],
		['😀', '😀'],
		['éa ôb', 'ÉÔ'],
		['   ', '?']
	]) {
		assert.equal(initials(name), want, name);
	}
});

test('a color stays the same for a device, and several devices get several', () => {
	const colors = new Set();
	for (let i = 0; i < 50; i++) {
		const color = colorOf(`device${i}`);
		assert.equal(color, colorOf(`device${i}`));
		assert.ok(color >= 0 && color < COLORS);
		colors.add(color);
	}
	assert.ok(colors.size >= COLORS / 2);
});

const list = [
	person('Me', { you: true, project: 'p', terminal: 'a', typing: 'a' }),
	person('Laptop', { project: 'p', terminal: 'a' }),
	person('Tablet', { project: 'p', terminal: 'b', typing: 'b' }),
	person('Phone'),
	person('Desktop', { project: 'q', terminal: 'c' })
];

test('people are grouped by terminal and project, without the user', () => {
	const names = (l) => l.map(nameOf);
	assert.deepEqual(names(others(list)), ['Laptop', 'Tablet', 'Phone', 'Desktop']);
	assert.deepEqual(names(atTerminal(list, 'a')), ['Laptop']);
	assert.deepEqual(names(atTerminal(list, 'b')), ['Tablet']);
	assert.deepEqual(names(atTerminal(list, 'x')), []);
	assert.deepEqual(names(atTerminal([person('A', { terminal: 't' }), person('B', { terminal: 't', typing: 't' })], 't')), ['B', 'A']);
	assert.deepEqual(names(inProject(list, { id: 'p', terminals: [{ id: 'a' }, { id: 'b' }] })), ['Laptop', 'Tablet']);
	assert.deepEqual(names(inProject(list, { id: 'r', terminals: null })), []);
	// Someone who types in a project is there, also with another one on display.
	assert.deepEqual(names(inProject([person('Laptop', { typing: 'z' })], { id: 'r', terminals: [{ id: 'z' }] })), ['Laptop']);
});

test('who types is said in words', () => {
	assert.equal(typingText(list, 'a'), '');
	assert.equal(typingText(list, 'b'), 'Tablet is typing');
	const typing = (n) => Array.from({ length: n }, (_, i) => person(`Laptop ${i + 1}`, { typing: 't' }));
	assert.equal(typingText(typing(2), 't'), 'Laptop 1 and Laptop 2 are typing');
	assert.equal(typingText(typing(3), 't'), '3 people are typing');
});

test('where a person is, is named as this window names it', () => {
	const projects = [{ id: 'p', name: 'web', terminals: [{ id: 'a', name: 'api' }] }];
	assert.equal(whereabouts(person('L', { project: 'p', terminal: 'a' }), projects), 'web · api');
	assert.equal(whereabouts(person('L', { project: 'p' }), projects), 'web');
	assert.equal(whereabouts(person('L', { project: 'p', typing: 'a' }), projects), 'Typing in web · api');
	assert.equal(whereabouts(person('L', { project: 'gone' }), projects), 'Location not shown');
	assert.equal(whereabouts(person('L'), projects), 'Location not shown');
});
