import assert from 'node:assert/strict';
import test from 'node:test';
import {
	endedText,
	followersText,
	followingText,
	linesUp,
	mayStart,
	scrollLine,
	stopsFollowing,
	TYPING_MS,
	viewOf
} from '../src/lib/domain/follow.ts';

const person = (device, fields = {}) => ({ id: device, person: { id: 'owner' }, device, ...fields });

test('following does not start while the user types', () => {
	assert.ok(mayStart(undefined, 0));
	assert.ok(!mayStart(1000, 1000));
	assert.ok(!mayStart(1000, 1000 + TYPING_MS - 1));
	assert.ok(mayStart(1000, 1000 + TYPING_MS));
});

test('what types or scrolls ends following, and keys to get somewhere do not', () => {
	for (const key of ['a', 'Z', '1', ' ', 'Enter', 'Escape', 'Backspace', 'ArrowUp', 'PageUp', 'Home', 'F5', 'Process', 'Dead']) {
		assert.ok(stopsFollowing(key), key);
	}
	for (const key of ['Tab', 'Shift', 'Control', 'Alt', 'AltGraph', 'Meta', 'CapsLock']) {
		assert.ok(!stopsFollowing(key), key);
	}
});

test('the position is counted from the bottom, up to the oldest line', () => {
	assert.equal(linesUp(500, 500), 0);
	assert.equal(linesUp(500, 488), 12);
	// The follower has a shorter history and shows the same line: 12 up from its own bottom.
	assert.equal(scrollLine(100, 12), 88);
	assert.equal(scrollLine(100, 0), 100);
	assert.equal(scrollLine(100, 101), 0);
	assert.equal(scrollLine(0, 7), 0);
	assert.equal(scrollLine(100, -3), 100);
});

const projects = [{ id: 'p', terminals: [{ id: 't' }, { id: 'u' }] }, { id: 'q' }];

test('the followed one is where this window can show them, or somewhere it cannot', () => {
	assert.deepEqual(viewOf(person('a', { project: 'p', terminal: 'u' }), projects), {
		project: projects[0],
		terminal: { id: 'u' }
	});
	assert.equal(viewOf(person('a', { project: 'p' }), projects).terminal, undefined);
	assert.equal(viewOf(person('a', { project: 'p', terminal: 'gone' }), projects).terminal, undefined);
	assert.equal(viewOf(person('a', { project: 'q', terminal: 't' }), projects).terminal, undefined);
	assert.equal(viewOf(person('a'), projects), undefined);
	assert.equal(viewOf(person('a', { project: 'secret', terminal: 't' }), projects), undefined);
});

test('what is said does not tell more than the name', () => {
	assert.equal(followingText('Rani', true), 'Following Rani');
	assert.equal(followingText('Rani', false), 'Rani is somewhere you cannot see');
	assert.equal(endedText('Rani', undefined), 'Stopped following Rani: they are no longer connected.');
	assert.equal(endedText('Rani', person('Rani')), 'Stopped following Rani: the two views would follow each other.');
});

test('the user is told who follows them', () => {
	const rani = person('Laptop', { person: { id: 'rani', name: 'Rani' } });
	assert.equal(followersText([]), '');
	assert.equal(followersText([rani]), 'Rani follows you');
	assert.equal(followersText([rani, person('Tablet')]), 'Rani and Tablet follow you');
	assert.equal(followersText([rani, person('Tablet'), person('Phone')]), '3 people follow you');
});
