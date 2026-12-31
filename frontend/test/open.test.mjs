import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mayShow, openTarget, TYPING } from '../src/lib/domain/open.ts';

const projects = [
	{ id: 'p1', terminals: [{ id: '1', name: 'api' }, { id: '2', name: 'web' }] },
	{ id: 'p2', terminals: [{ id: '3', name: 'api' }] },
	{ id: 'p3', terminals: null }
];

/** Opens the target, and returns what was done to the page. */
function open(projectId, name, list = projects) {
	const done = [];
	const terminal = openTarget(
		{ projectId, name },
		{
			projects: list,
			closeSettings: () => done.push('close settings'),
			show: (id) => done.push(`show ${id}`),
			select: (t) => done.push(`select ${t.id}`)
		}
	);
	return { done, terminal: terminal?.id };
}

test('the terminal is found by project and name', () => {
	assert.deepEqual(open('p1', 'web'), { done: ['close settings', 'select 2'], terminal: '2' });
	assert.deepEqual(open('p2', 'api'), { done: ['close settings', 'select 3'], terminal: '3' });
});

test('a reopened terminal is found by its new ID', () => {
	const reopened = [{ id: 'p1', terminals: [{ id: '9', name: 'api' }] }];
	assert.deepEqual(open('p1', 'api', reopened), { done: ['close settings', 'select 9'], terminal: '9' });
});

test('without the terminal, its project is shown', () => {
	assert.deepEqual(open('p1', 'docs'), { done: ['close settings', 'show p1'], terminal: undefined });
	assert.deepEqual(open('p3', 'api'), { done: ['close settings', 'show p3'], terminal: undefined });
});

test('without the project, the page stays as it is', () => {
	assert.deepEqual(open('p4', 'api'), { done: [], terminal: undefined });
	assert.deepEqual(open('p1', 'api', []), { done: [], terminal: undefined });
});

test('an agent changes nothing while the user is busy', () => {
	const idle = { now: 100_000, key: 0, settingsOpen: false, dialogOpen: false, following: false };
	assert.ok(mayShow(idle));
	assert.ok(mayShow({ ...idle, key: idle.now - TYPING }));
	assert.ok(!mayShow({ ...idle, key: idle.now - TYPING + 1 }));
	for (const busy of ['settingsOpen', 'dialogOpen', 'following']) assert.ok(!mayShow({ ...idle, [busy]: true }), busy);
});
