import assert from 'node:assert/strict';
import { test } from 'node:test';
import { sendsAltBackspace } from '../src/lib/keys.ts';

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
