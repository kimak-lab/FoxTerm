import assert from 'node:assert/strict';
import { test } from 'node:test';
import { lockWarning, silentText, timeLeft } from '../src/lib/domain/lock.ts';

test('the time that is left is never too long', () => {
	const now = Date.parse('2027-01-10T12:00:00Z');
	const after = (ms) => timeLeft(new Date(now + ms).toISOString(), now);
	const hour = 3_600_000;
	assert.equal(after(6 * 24 * hour + 23 * hour), '6 days');
	assert.equal(after(48 * hour), '2 days');
	assert.equal(after(48 * hour - 1), '47 hours');
	assert.equal(after(2 * hour - 1), '119 minutes');
	assert.equal(after(1), '1 minute');
	assert.equal(after(-hour), '1 minute');
});

test('warns before the last organization is left', () => {
	const accounts = [{ id: 'a', signedOut: false }, { id: 'b', signedOut: false }, { id: 'c', signedOut: true }];
	const one = { account: 'a', org: '1' };
	const locks = (memberships, leaving) => lockWarning(accounts, memberships, leaving) !== '';
	assert.equal(locks([one], one), true);
	assert.equal(locks([one], { account: 'a' }), true);
	assert.equal(locks([one, { account: 'a', org: '2' }], one), false);
	assert.equal(locks([one, { account: 'a', org: '2' }], { account: 'a' }), true);
	assert.equal(locks([one, { account: 'b', org: '1' }], one), false); // another server can use the same ID
	assert.equal(locks([one, { account: 'c', org: '3' }], one), true);
});

test('names the server if there is one', () => {
	const a = { address: 'https://foxterm.example.com', signedOut: false };
	assert.equal(silentText([a, { address: 'https://old.example.com', signedOut: true }]), 'foxterm.example.com does not answer');
	assert.equal(silentText([a, { address: 'http://localhost:8080', signedOut: false }]), 'Your servers do not answer');
});
