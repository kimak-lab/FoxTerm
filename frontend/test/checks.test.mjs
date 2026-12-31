import assert from 'node:assert/strict';
import test from 'node:test';
import { duration, explain, failedIn, look, lookLabel, resultOf, sharedWith } from '../src/lib/domain/checks.ts';

const result = (state, more = {}) => ({ projectId: 'p', terminals: ['a', 'b'], command: 'npm test', state, stale: false, code: 0, started: '2027-01-01T00:00:00Z', ended: '2027-01-01T00:01:05Z', ...more });
const project = { terminals: [{ id: 'a', name: 'claude' }, { id: 'b', name: 'codex' }, { id: 'c', name: 'other' }] };

test('a result only counts until an agent works again', () => {
	assert.equal(look(), 'none');
	assert.equal(look(result('')), 'none');
	for (const state of ['running', 'passed', 'failed', 'timed-out', 'canceled']) assert.equal(look(result(state)), state);
	assert.equal(look(result('passed', { stale: true })), 'outdated');
	assert.equal(look(result('failed', { stale: true })), 'outdated');
	assert.equal(look(result('running', { stale: true })), 'running');
});

test('every look has words of its own', () => {
	const looks = ['none', 'running', 'passed', 'failed', 'outdated', 'timed-out', 'canceled'];
	assert.equal(new Set(looks.map(lookLabel)).size, looks.length);
	assert.equal(lookLabel('failed'), 'Failed');
	assert.match(explain(result('failed', { code: 3 })), /with 3/);
	assert.match(explain(result('failed', { code: -1 })), /signal/);
	assert.match(explain(result('passed', { stale: true })), /passed, but/);
	assert.match(explain(result('failed', { stale: true })), /did not pass/);
});

test('sessions in one folder share the result', () => {
	const overview = { projects: {}, results: [result('failed')] };
	assert.equal(resultOf(overview, 'b'), overview.results[0]);
	assert.equal(resultOf(overview, 'c'), undefined);
	assert.equal(resultOf({ projects: null, results: null }, 'a'), undefined);
	assert.deepEqual(sharedWith(overview.results[0], project, 'a'), ['codex']);
	assert.equal(failedIn(overview, project), 2);
	assert.equal(failedIn({ projects: {}, results: [result('failed', { stale: true })] }, project), 0);
});

test('how long it took', () => {
	assert.equal(duration(result('passed')), '1:05');
	assert.equal(duration(result('passed', { ended: '2027-01-01T00:00:09.4Z' })), '0:09');
});
