import assert from 'node:assert/strict';
import test from 'node:test';
import { choose, countOn, grouped, toolOn } from '../src/lib/domain/agent-tools.ts';

const run = { name: 'run', group: 'prompts', on: true };
const send = { name: 'send', group: 'prompts', on: true };
const risky = { name: 'risky', group: 'other', on: false };

test('a tool has its default until the user chooses', () => {
	for (const none of [null, undefined, {}]) {
		assert.equal(toolOn(none, run), true);
		assert.equal(toolOn(none, risky), false);
	}
	assert.equal(toolOn({ run: false }, run), false);
	assert.equal(toolOn({ risky: true }, risky), true);
	assert.equal(countOn({ run: false }, [run, send, risky]), 1);
});

test('only what differs from the default is saved', () => {
	const before = { send: false };
	assert.deepEqual(choose(before, [run, risky], false), { send: false, run: false });
	assert.deepEqual(choose(before, [run, send, risky], true), { risky: true });
	assert.deepEqual(before, { send: false });
	assert.deepEqual(choose(null, [run], true), {});
});

test('the groups keep their order', () => {
	assert.deepEqual([...grouped([run, risky, send])], [['prompts', [run, send]], ['other', [risky]]]);
});
