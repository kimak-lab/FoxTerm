import assert from 'node:assert/strict';
import test from 'node:test';
import { editorsWarning, installed, lastUsed, openLabel } from '../src/lib/domain/editors.ts';

const of = (id, name, path) => ({ id, name, path, remoteNote: '' });
const code = of('vscode', 'VS Code', '');
const cursor = of('cursor', 'Cursor', '/usr/bin/cursor');
const zed = of('zed', 'Zed', '/usr/bin/zed');
const list = [code, cursor, zed];

test('only editors on this computer are offered', () => {
	assert.deepEqual(installed(list), [cursor, zed]);
	assert.deepEqual(installed([]), []);
});

test('the last editor is remembered for each computer', () => {
	const last = { '': 'cursor', pc: 'zed', mac: 'vscode' };
	assert.equal(lastUsed(list, last, ''), cursor);
	assert.equal(lastUsed(list, last, 'pc'), zed);
	// It is no longer installed.
	assert.equal(lastUsed(list, last, 'mac'), undefined);
	assert.equal(lastUsed(list, last, 'laptop'), undefined);
	assert.equal(lastUsed(list, null, ''), undefined);
	assert.equal(lastUsed([], last, ''), undefined);
});

test('the label says where the project is', () => {
	assert.equal(openLabel(cursor), 'Open in Cursor');
	assert.equal(openLabel(zed, 'desktop'), 'Open in Zed, on desktop');
});

test('the warning says that agents may run commands there', () => {
	assert.match(editorsWarning('desktop'), /including agents, .* run commands on desktop\./);
});
