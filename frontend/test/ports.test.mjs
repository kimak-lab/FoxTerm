import assert from 'node:assert/strict';
import { test } from 'node:test';
import { parsePort, portRow, portURL, turnedOn } from '../src/lib/domain/ports.ts';

const state = (o) => ({ remote: 8000, local: 8000, status: 'on', moved: '', blocked: false, message: '', ...o });

test('a port that is off can be turned on only with a connection', () => {
	const row = portRow({ remote: 6006 }, undefined, true);
	assert.deepEqual(row, { on: false, here: 'localhost:6006', status: 'Off', canOpen: false, canToggle: true, notes: [], message: '' });
	const offline = portRow({ remote: 6006 }, undefined, false);
	assert.equal(offline.status, 'Disconnected');
	assert.equal(offline.canToggle, false);
});

test('a port that is on can be opened and turned off', () => {
	const row = portRow({ remote: 8000 }, state(), true);
	assert.equal(row.status, 'On');
	assert.equal(row.here, 'localhost:8000');
	assert.ok(row.on && row.canOpen && row.canToggle);
	assert.deepEqual(row.notes, []);
});

test('a port without a connection is disconnected, and can still be turned off', () => {
	for (const online of [true, false]) {
		const row = portRow({ remote: 8000 }, state({ status: 'waiting', message: 'The connection to desktop was lost.' }), online);
		assert.equal(row.status, 'Disconnected');
		assert.equal(row.canOpen, false);
		assert.ok(row.on && row.canToggle);
		assert.equal(row.message, 'The connection to desktop was lost.');
	}
});

test('a port that connects has no number here yet', () => {
	const row = portRow({ remote: 8000 }, state({ status: 'connecting', local: 0 }), true);
	assert.equal(row.here, '—');
	assert.equal(row.status, 'Connecting…');
	assert.equal(row.canOpen, false);
});

test('another number here comes with the reason', () => {
	const starts = {
		chosen: 'You chose 8001 for port 8000.',
		'in-use': '8000 is in use on this computer, so it is 8001 here.',
		rights: 'Port 8000 needs administrator rights on this computer, so it is 8001 here.',
		reserved: 'Port 8000 is reserved on this computer, so it is 8001 here.',
		blocked: 'Your browser blocks port 8000, so it is 8001 here.'
	};
	for (const [moved, start] of Object.entries(starts)) {
		const row = portRow({ remote: 8000 }, state({ local: 8001, moved }), true);
		assert.equal(row.here, 'localhost:8001');
		assert.equal(row.notes.length, 1);
		assert.ok(row.notes[0].startsWith(start), row.notes[0]);
		assert.match(row.notes[0], /addresses that name port 8000 may not work\.$/);
	}
});

test('a chosen number shows while the port is off', () => {
	const row = portRow({ remote: 8000, local: 8001 }, undefined, true);
	assert.equal(row.here, 'localhost:8001');
	assert.ok(row.notes[0].startsWith('You chose 8001 for port 8000.'));
});

test('a number that browsers refuse cannot be opened', () => {
	const row = portRow({ remote: 6000, local: 6000 }, state({ remote: 6000, local: 6000, blocked: true }), true);
	assert.equal(row.canOpen, false);
	assert.deepEqual(row.notes, ['Your browser blocks port 6000. Choose another number for this computer to open it.']);
});

test('a port that was turned off for a reason says why', () => {
	const off = state({ status: 'off', local: 0, message: 'desktop turned this port off.' });
	const row = portRow({ remote: 8000 }, off, true);
	assert.equal(row.on, false);
	assert.equal(row.status, 'Off');
	assert.equal(row.message, 'desktop turned this port off.');
	assert.equal(turnedOn(off), false);
	assert.equal(turnedOn(state({ status: 'waiting' })), true);
});

test('only whole numbers from 1 to 65535 are ports', () => {
	for (const [text, number] of [['5173', 5173], [' 80 ', 80], ['65535', 65535]]) assert.equal(parsePort(text), number);
	for (const text of ['', '0', '65536', '-1', '1e3', '0x50', '8.0', 'http']) assert.equal(parsePort(text), undefined, text);
});

test('the address of a port keeps the path', () => {
	assert.equal(portURL(8001), 'http://localhost:8001/');
	assert.equal(portURL(8001, '/a?b=1#c'), 'http://localhost:8001/a?b=1#c');
});
