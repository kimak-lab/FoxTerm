import assert from 'node:assert/strict';
import test from 'node:test';
import { fromKey, groups, keyOf, title } from '../src/lib/domain/own-profiles.ts';

const of = (browser, directory, name, account = '') => ({ browser, path: `/${browser}`, directory, name, account, lastUsed: false });
const list = [of('Chrome', 'Default', 'Work', 'a@example.com'), of('Brave', 'Default', 'Work'), of('Chrome', 'Profile 1', 'Work', 'b@example.com')];

test('profiles with the same name or folder are told apart', () => {
	assert.equal(new Set(list.map(keyOf)).size, 3);
	for (const p of list) assert.equal(fromKey(list, keyOf(p)), p);
	assert.deepEqual(list.map(title), ['Work (a@example.com)', 'Work (Default)', 'Work (b@example.com)']);
});

test('a profile of FoxTerm, or one that is gone, is none of them', () => {
	for (const key of ['', 'b5caf7fd432efa96', 'own:', keyOf(of('Chrome', 'Profile 9', 'Work'))]) assert.equal(fromKey(list, key), undefined);
});

test('they are grouped by browser, in the order of the list', () => {
	assert.deepEqual(groups(list), [
		{ browser: 'Chrome', profiles: [list[0], list[2]] },
		{ browser: 'Brave', profiles: [list[1]] }
	]);
	assert.deepEqual(groups([]), []);
});
