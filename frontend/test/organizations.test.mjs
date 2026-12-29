import assert from 'node:assert/strict';
import test from 'node:test';
import { hostOf, invites, isLastOwner, labelOf, mayChangeRole, mayRemove, newDevice, sourceOf, directoryText } from '../src/lib/domain/organizations.ts';

const member = (role) => ({ role });

test('what a role can do', () => {
	assert.deepEqual(invites('owner'), ['member', 'admin', 'owner']);
	assert.deepEqual(invites('admin'), ['member']);
	for (const role of ['member', undefined, 'later']) {
		assert.deepEqual(invites(role), []);
		assert.equal(mayRemove(role, member('member')), false);
		assert.equal(mayChangeRole(role), false);
	}
	assert.equal(mayRemove('admin', member('member')), true);
	assert.equal(mayRemove('admin', member('admin')), false);
	assert.equal(mayRemove('admin', member('owner')), false);
	assert.equal(mayRemove('owner', member('owner')), true);
});

test('an organization keeps an Owner', () => {
	const list = [member('owner'), member('admin')];
	assert.equal(isLastOwner({ list }, list[0]), true);
	assert.equal(isLastOwner({ list }, list[1]), false);
	assert.equal(isLastOwner({ list: [...list, member('owner')] }, list[0]), false);
});

test('a device that was added after joining is new for a week', () => {
	const now = Date.parse('2026-12-28T12:00:00Z');
	const joined = '2026-12-01T12:00:00Z';
	assert.equal(newDevice({ joined, newestDevice: '2026-12-27T12:00:00Z' }, now), true);
	assert.equal(newDevice({ joined, newestDevice: '2026-12-20T12:00:00Z' }, now), false);
	assert.equal(newDevice({ joined: '2026-12-27T12:00:00Z', newestDevice: '2026-12-27T11:00:00Z' }, now), false);
	assert.equal(newDevice({ joined }, now), false);
});

test('only a web page is opened as the source of a server', () => {
	assert.equal(sourceOf({ source: 'https://example.com/x' }), 'https://example.com/x');
	for (const source of ['', 'javascript:alert(1)', 'file:///etc/passwd', 'foxterm:x']) assert.equal(sourceOf({ source }), '');
});

test('names', () => {
	assert.equal(labelOf('admin'), 'Admin');
	assert.equal(labelOf('later'), 'later');
	assert.equal(hostOf('https://foxterm.example.com:8443'), 'foxterm.example.com:8443');
	assert.equal(hostOf('http://127.0.0.1:8080'), 'http://127.0.0.1:8080');
});

test('the directory of a company in words', () => {
	const at = (d) => `<${d}>`;
	assert.equal(directoryText({ on: true, users: 1, joined: 0, maker: 'Rani' }, at), 'Connected by Rani. It has 1 person (0 joined) and 0 groups. It has not called yet.');
	assert.equal(directoryText({ on: true, users: 3, joined: 2, groups: 1, called: 'now' }, at), 'Connected. It has 3 people (2 joined) and 1 group. It has called last on <now>.');
});
