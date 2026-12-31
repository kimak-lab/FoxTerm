import assert from 'node:assert/strict';
import { test } from 'node:test';
import { candidates, defaultDuration, durationLabel, durationsUnder, policyText, projectRoleName, rolesUnder, sameName, expiry, expiryHours, SCREEN_HOURS, screenHoursLabel, screenShareState, hasLeft, looseModes, sameGuest, shareState, shortName, teamName, watchedBy, watchingText, wayLabel } from '../src/lib/domain/sharing.ts';

const share = { account: 'a', org: 'o', member: 'm' };

test('a share ends after the days that were chosen', () => {
	const now = Date.parse('2026-12-28T10:00:00Z');
	assert.equal(expiry(30, now), '2027-01-27T10:00:00.000Z');
	assert.equal(durationLabel(1), '1 day');
	assert.equal(durationLabel(30), '30 days');
});

test('nobody shares with themselves', () => {
	assert.deepEqual(candidates([{ id: 'me' }, { id: 'budi' }], 'me'), [{ id: 'budi' }]);
	assert.deepEqual(candidates(null, 'me'), []);
});

test('a guest is only the same in the same organization of the same server', () => {
	assert.ok(sameGuest(share, { ...share }));
	assert.ok(!sameGuest(share, { ...share, account: 'b' }));
	assert.ok(!sameGuest(share, { ...share, org: 'p' }));
	assert.ok(!sameGuest(share, { ...share, member: 'n' }));
});

test('who watches is found by terminal', () => {
	const terminals = [{ id: '1', name: 'Claude' }, { id: '2', name: 'Shell' }];
	const guests = [{ ...share, name: 'Budi', terminals: ['2', '9'] }, { ...share, member: 'x', name: 'Rani', terminals: ['1'] }];
	assert.deepEqual(watchedBy(share, guests, terminals), ['Shell']);
	assert.deepEqual(watchedBy(share, [{ ...share, terminals: null }], terminals), []);
});

test('what is said about who watches', () => {
	assert.equal(watchingText([]), '');
	assert.equal(watchingText([{ name: 'Budi <budi@example.com>' }]), 'Budi is watching');
	// One person with two computers.
	assert.equal(watchingText([{ name: 'Budi' }, { name: 'Budi' }]), 'Budi is watching');
	assert.equal(watchingText([{ name: 'Budi' }, { name: 'Rani' }, { name: 'Tono' }]), 'Budi, Rani and Tono are watching');
	assert.equal(shortName(''), 'A member');
	assert.equal(shortName('A <b> C'), 'A <b> C');
});

test('modes that act without asking are pointed out', () => {
	const modes = [{ mode: '' }, { mode: 'manual' }, { mode: 'plan' }, { mode: 'acceptEdits' }, { mode: 'auto' }, { mode: 'default' }];
	assert.deepEqual(looseModes(modes).map((m) => m.mode), ['acceptEdits', 'auto', 'default']);
	assert.deepEqual(looseModes(null), []);
});

test('a computer of somebody else has the name of the person first', () => {
	assert.equal(teamName({ person: 'Budi', name: 'laptop' }), 'Budi · laptop');
	assert.equal(teamName({ person: '', name: 'laptop' }), 'laptop');
});

test('somebody who has left is not shown as if they could still watch', () => {
	const share = { account: 'a', org: 'acme', member: 'budi' };
	const org = { account: 'a', org: 'acme' };
	assert.equal(hasLeft(share, org, [{ id: 'rani' }]), true);
	assert.equal(hasLeft(share, org, []), true);
	assert.equal(hasLeft(share, org, [{ id: 'budi' }]), false);
	assert.equal(hasLeft(share, org, undefined), false); // the server does not answer
	assert.equal(hasLeft(share, undefined, []), false);
	assert.equal(hasLeft(share, { account: 'b', org: 'acme' }, []), false);
	assert.equal(shareState({ over: false, now: 'viewer' }, true, 'May 1'), 'not a member anymore');
	assert.equal(shareState({ over: false, now: 'viewer', group: 'g' }, true, 'May 1'), 'this group is not there anymore');
	assert.equal(shareState({ over: false, now: 'viewer' }, false, 'May 1'), 'can watch until May 1');
	assert.equal(shareState({ over: false, now: 'full' }, false, 'May 1'), 'has full access until May 1');
	assert.equal(shareState({ over: true, now: 'full' }, false, 'May 1'), 'ended May 1');
});

test('a policy only takes choices away', () => {
	assert.deepEqual(rolesUnder(undefined, false), ['viewer', 'proposer', 'full']);
	assert.deepEqual(rolesUnder({ maxRole: 'proposer' }, false), ['viewer', 'proposer']);
	assert.deepEqual(rolesUnder({ maxRole: 'of a newer server' }, false), ['viewer']);
	assert.deepEqual(rolesUnder({}, true), ['viewer', 'proposer']); // full access is only for a person
	assert.deepEqual(durationsUnder({}), [1, 7, 30, 90]);
	assert.deepEqual(durationsUnder({ maxDays: 7 }), [1, 7]);
	assert.deepEqual(durationsUnder({ maxDays: 14 }), [1, 7, 14]);
	assert.equal(defaultDuration('viewer', [1, 7, 30, 90]), 30);
	assert.equal(defaultDuration('full', [1, 7, 30, 90]), 7);
	assert.equal(defaultDuration('full', [1, 3]), 3);
});

test('a policy is told in words', () => {
	assert.equal(policyText({}), '');
	assert.equal(policyText({ maxRole: 'full' }), '');
	assert.equal(policyText({ maxRole: 'viewer', maxDays: 7 }), 'others can only watch, sharing ends after 7 days at most');
	assert.match(policyText({ maxRole: 'newer' }), /only watch/);
});

test('full access takes the name of the person', () => {
	assert.ok(sameName('  budi   santoso ', 'Budi Santoso'));
	assert.ok(!sameName('Budi', 'Budi Santoso'));
	assert.ok(!sameName('', ''));
});

test('a group is shared with whoever is in it', () => {
	const group = { account: 'a', org: 'o', member: '', group: 'g' };
	assert.ok(sameGuest({ ...share, groups: ['g'] }, group));
	assert.ok(!sameGuest({ ...share, groups: ['h'] }, group));
	assert.ok(!sameGuest({ ...share, org: 'p', groups: ['g'] }, group));
	assert.ok(!sameGuest({ ...share, member: '', groups: null }, group));
	assert.equal(hasLeft(group, share, [], [{ id: 'g' }]), false);
	assert.equal(hasLeft(group, share, [], []), true);
	assert.equal(hasLeft(group, share, [], undefined), false);
	assert.equal(projectRoleName('newer'), 'newer');
});

test('the way of a connection', () => {
	assert.equal(wayLabel({ relayed: false, direct: false }), 'Direct');
	assert.equal(wayLabel({ relayed: true, direct: false }), 'Over the internet');
	assert.equal(wayLabel({ relayed: true, direct: true }), 'Over the internet, without the relay');
});

test('says who may see the screen, and for how long', () => {
	const t = 'today';
	assert.equal(screenShareState({ over: false, now: false }, t), 'can watch while you share, until today');
	assert.equal(screenShareState({ over: false, now: true, control: true }, t), 'can open the screen and use the mouse and keyboard until today');
	assert.equal(screenShareState({ over: false, now: false, control: true }, t), 'can only watch while you share, because of a policy, until today');
	assert.equal(screenShareState({ over: true, now: true, control: true }, t), 'ended today');
	assert.deepEqual(SCREEN_HOURS.map(screenHoursLabel), ['1 hour', '4 hours', '1 day', '7 days']);
	assert.equal(expiryHours(4, 0), '1970-01-01T04:00:00.000Z');
	assert.equal(policyText({ noScreens: true }), 'nobody can share their screen with others');
	assert.equal(policyText({ noWikiAgents: true }), 'agents cannot use the wiki');
});
