import assert from 'node:assert/strict';
import { test } from 'node:test';
import { sendsAltBackspace, sendsQueued } from '../src/lib/domain/keys.ts';

const key = (more) => ({ key: 'Backspace', ctrlKey: true, shiftKey: false, altKey: false, metaKey: false, ...more });

test('Ctrl+Backspace is replaced, except in a shell on Windows', () => {
	for (const [shell, windows, want] of [
		[false, false, true], // Claude Code or Codex on Linux
		[true, false, true], // a shell on Linux
		[false, true, true], // Claude Code or Codex on Windows
		[true, true, false] // a shell on Windows
	]) {
		assert.equal(sendsAltBackspace(key(), shell, windows), want, `shell=${shell} windows=${windows}`);
	}
});

test('other keys are left to xterm.js', () => {
	for (const more of [{ ctrlKey: false }, { shiftKey: true }, { altKey: true }, { metaKey: true }, { key: 'h' }]) {
		assert.equal(sendsAltBackspace(key(more), false, false), false, JSON.stringify(more));
	}
});

test('Ctrl+Enter sends the queued messages, only in Claude Code', () => {
	const enter = (more) => key({ key: 'Enter', ...more });
	assert.equal(sendsQueued(enter(), true), true);
	assert.equal(sendsQueued(enter(), false), false);
	for (const more of [{ ctrlKey: false }, { shiftKey: true }, { altKey: true }, { metaKey: true }, { key: 's' }]) {
		assert.equal(sendsQueued(enter(more), true), false, JSON.stringify(more));
	}
});
