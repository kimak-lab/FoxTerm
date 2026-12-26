import assert from 'node:assert/strict';
import { mock, test } from 'node:test';
import { isOnScreen, reporter, visibleTerminals } from '../src/lib/domain/visible.ts';

const terminals = [
	{ id: '1', name: 'api' },
	{ id: '2', name: 'web' },
	{ id: 'pc:3', name: 'docs' }
];
const all = new Set(['api', 'web', 'docs']);
const view = (over) => visibleTerminals({ settingsOpen: false, terminals, onScreen: all, ...over });

test('the tiles on screen are shown, with their full IDs', () => {
	assert.deepEqual(view(), ['1', '2', 'pc:3']);
	assert.deepEqual(view({ onScreen: new Set(['web']) }), ['2'], 'the others are scrolled out of sight');
	assert.deepEqual(view({ onScreen: new Set() }), []);
});

test('nothing is shown while something covers the terminals', () => {
	assert.deepEqual(view({ covered: true }), []);
	assert.deepEqual(view({ covered: true, maximized: { id: '2' } }), []);
});

test('only the terminals of the project on display are shown', () => {
	assert.deepEqual(view({ terminals: [{ id: '4', name: 'shell' }] }), []);
	assert.deepEqual(view({ terminals: [] }), []);
});

test('a maximized terminal covers the others', () => {
	assert.deepEqual(view({ maximized: terminals[2] }), ['pc:3']);
	assert.deepEqual(view({ maximized: terminals[0], onScreen: new Set() }), ['1']);
});

test('the settings page covers all terminals', () => {
	assert.deepEqual(view({ settingsOpen: true }), []);
	assert.deepEqual(view({ settingsOpen: true, maximized: terminals[0] }), []);
});

test('a tile is on screen if half of it, or of the area, can be seen', () => {
	assert.equal(isOnScreen(0, 300, 600), false);
	assert.equal(isOnScreen(149, 300, 600), false);
	assert.equal(isOnScreen(150, 300, 600), true);
	assert.equal(isOnScreen(300, 300, 600), true);
	assert.equal(isOnScreen(200, 900, 400), true, 'a tile taller than the area');
	assert.equal(isOnScreen(199, 900, 400), false);
	assert.equal(isOnScreen(0, 0, 0), false, 'not laid out yet');
});

/** Lets the calls that wait for a promise run. */
const settle = () => new Promise((resolve) => setImmediate(resolve));

test('the list is only sent when it changes', async () => {
	mock.timers.enable({ apis: ['setTimeout'] });
	const calls = [];
	const report = reporter(async (ids) => calls.push(ids));
	const after = async (...lists) => {
		for (const ids of lists) report(ids);
		mock.timers.tick(100);
		await settle();
		return calls.splice(0);
	};

	assert.deepEqual(await after([]), [[]], 'the first report, also if empty');
	assert.deepEqual(await after([]), []);
	assert.deepEqual(await after(['2', '1']), [['1', '2']]);
	assert.deepEqual(await after(['1', '2'], ['2', '1']), [], 'the same terminals');
	assert.deepEqual(await after([], ['1', '2']), [], 'gone only while the tiles were rebuilt');
	assert.deepEqual(await after(['1'], ['pc:3']), [['pc:3']], 'the last one counts');
	mock.timers.reset();
});

test('calls are made one at a time, and a failed one is made again', async () => {
	mock.timers.enable({ apis: ['setTimeout'] });
	const calls = [];
	const answers = [];
	const report = reporter((ids) => {
		calls.push(ids);
		return new Promise((resolve, reject) => answers.push({ resolve, reject }));
	});
	const next = async (ids) => {
		report(ids);
		mock.timers.tick(100);
		await settle();
	};

	await next(['1']);
	await next(['2']);
	assert.deepEqual(calls, [['1']], 'the second waits for the first');
	answers[0].resolve();
	await settle();
	assert.deepEqual(calls, [['1'], ['2']]);
	answers[1].reject(new Error('no app'));
	await settle();
	await next(['2']);
	assert.deepEqual(calls, [['1'], ['2'], ['2']]);
	mock.timers.reset();
});
