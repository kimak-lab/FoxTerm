import assert from 'node:assert/strict';
import { test } from 'node:test';
import { OutputOrder } from '../src/lib/domain/updates.ts';

const output = (viewer, seq) => ({ id: 't', viewer, seq, data: `${viewer}${seq} ` });

function order() {
	let written = '';
	const o = new OutputOrder(({ data }) => (written += data));
	return { o, written: () => written };
}

test('output is held back until the screen is there', () => {
	const { o, written } = order();
	o.receive(output('a', 3));
	o.receive(output('a', 2));
	assert.equal(written(), '');
	o.start('a', 1);
	assert.equal(written(), 'a2 a3 ');
});

test('output that arrives out of order is put in order, and only used once', () => {
	const { o, written } = order();
	o.start('a', 1);
	for (const seq of [4, 2, 2, 1, 3, 3, 5]) o.receive(output('a', seq));
	assert.equal(written(), 'a2 a3 a4 a5 ');
});

test('output for an earlier viewer of the same terminal is ignored', () => {
	const { o, written } = order();
	o.receive(output('old', 2));
	o.receive(output('new', 2));
	o.start('new', 1);
	o.receive(output('old', 3));
	o.receive(output('new', 3));
	assert.equal(written(), 'new2 new3 ');
});
