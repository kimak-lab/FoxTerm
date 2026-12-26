import assert from 'node:assert/strict';
import { test } from 'node:test';
import { TypingQueue } from '../src/lib/domain/typing.ts';

/** A queue whose sends finish when next is called. */
function queue() {
	const sent = [];
	const open = [];
	const q = new TypingQueue((data, confirmId) => {
		sent.push([data, confirmId]);
		return new Promise((resolve, reject) => open.push({ resolve, reject }));
	});
	const settle = async (how, value) => {
		open.shift()[how](value);
		await new Promise((r) => setTimeout(r));
	};
	return { q, sent, next: () => settle('resolve'), fail: () => settle('reject', new Error('refused')) };
}

test('typing during a call is sent together afterwards, in order', async () => {
	const { q, sent, next } = queue();
	for (const key of 'abc') void q.type(key, '');
	assert.deepEqual(sent, [['a', '']]);
	await next();
	assert.deepEqual(sent, [['a', ''], ['bc', '']]);
	await next();
	void q.type('d', '');
	assert.deepEqual(sent.at(-1), ['d', '']);
});

test('typing for different questions is not mixed', async () => {
	const { q, sent, next } = queue();
	void q.type('a', '');
	void q.type('b', '');
	void q.type('\r', 'one');
	void q.type('\r', 'two');
	await next();
	await next();
	await next();
	assert.deepEqual(sent, [['a', ''], ['b', ''], ['\r', 'one'], ['\r', 'two']]);
});

test('what was typed after a refused batch is dropped, and later typing works', async () => {
	const { q, sent, fail } = queue();
	void q.type('\r', 'old');
	void q.type('x', 'old');
	await fail();
	void q.type('y', 'new');
	assert.deepEqual(sent, [['\r', 'old'], ['y', 'new']]);
});
