import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
	buttonBit,
	buttonName,
	draggedWith,
	heldKey,
	isWebAddress,
	jpegURL,
	keyAction,
	MAX_PASTE,
	modifiersOf,
	picturePoint,
	readMessage,
	shownAddress,
	tooLongToPaste,
	wheelPixels
} from '../src/lib/domain/browser-panel.ts';

const text = (value) => Uint8Array.from([0, ...new TextEncoder().encode(value)]);
const key = (name, more = {}) => ({
	key: name,
	code: '',
	keyCode: 0,
	isComposing: false,
	ctrlKey: false,
	shiftKey: false,
	altKey: false,
	metaKey: false,
	...more
});

test('reads the messages of the app', () => {
	assert.deepEqual(readMessage(text('{"type":"notice","text":"<b>no</b>"}')), { type: 'notice', text: '<b>no</b>' });
	assert.equal(readMessage(Uint8Array.from([1, 0, 0, 1, 2, 0xff, 0xd8])).seq, 258);
	assert.deepEqual([...readMessage(Uint8Array.from([1, 0, 0, 0, 1, 0xff, 0xd8])).jpeg], [0xff, 0xd8]);
	// A number is read where it is, also in a part of a larger buffer.
	assert.equal(readMessage(Uint8Array.from([9, 9, 1, 0, 0, 0, 7, 0xff]).subarray(2)).seq, 7);
});

test('takes nothing else for a message', () => {
	for (const data of [
		new Uint8Array(),
		text('not JSON'),
		text('null'),
		text('{"type":"open"}'),
		Uint8Array.from([1, 0, 0, 0, 1]),
		Uint8Array.from([2, 0xff, 0xd8])
	]) {
		assert.equal(readMessage(data), undefined);
	}
});

test('a page cannot keep the keyboard', () => {
	assert.equal(keyAction(key('F6')), 'leave');
	assert.equal(keyAction(key('F6', { shiftKey: true })), 'leave');
	assert.equal(keyAction(key('l', { ctrlKey: true })), 'leave');
	assert.equal(keyAction(key('l', { metaKey: true })), 'leave');
	for (const name of ['Tab', 'Escape', 'Enter', 'l', 'F5']) assert.equal(keyAction(key(name)), 'send', name);
	assert.equal(keyAction(key('b', { ctrlKey: true })), 'send');
});

test('keys of an input method are not sent', () => {
	for (const e of [
		key('a', { isComposing: true }),
		key('Enter', { keyCode: 229 }),
		key('Dead'),
		key('Process'),
		key('Unidentified'),
		key('F6', { isComposing: true })
	]) {
		assert.equal(keyAction(e), 'compose');
	}
});

test('the clipboard goes through the window of the app', () => {
	assert.equal(keyAction(key('v', { ctrlKey: true })), 'paste');
	assert.equal(keyAction(key('V', { ctrlKey: true, shiftKey: true })), 'paste');
	assert.equal(keyAction(key('v', { metaKey: true })), 'paste');
	assert.equal(keyAction(key('м', { ctrlKey: true, code: 'KeyV' })), 'paste');
	assert.equal(keyAction(key('Insert', { shiftKey: true })), 'paste');
	assert.equal(keyAction(key('c', { ctrlKey: true })), 'copy');
	assert.equal(keyAction(key('C', { ctrlKey: true, shiftKey: true })), 'copy');
	assert.equal(keyAction(key('Insert', { ctrlKey: true })), 'copy');
	assert.equal(keyAction(key('x', { metaKey: true })), 'cut');
	// AltGr types.
	assert.equal(keyAction(key('@', { ctrlKey: true, altKey: true })), 'send');
});

test('a key that goes up is matched with the one that went down', () => {
	assert.equal(heldKey(key('A', { code: 'KeyA' })), heldKey(key('a', { code: 'KeyA' })));
	assert.equal(heldKey(key('A')), heldKey(key('a')));
	assert.notEqual(heldKey(key('b', { code: 'Unidentified' })), heldKey(key('Control', { code: 'Unidentified' })));
});

test('turns the mouse into what the browser takes', () => {
	assert.equal(modifiersOf(key('', { altKey: true, shiftKey: true })), 9);
	assert.equal(modifiersOf(key('', { ctrlKey: true, metaKey: true })), 6);
	assert.deepEqual([0, 1, 2, 3, 4, 5].map(buttonName), ['left', 'middle', 'right', 'back', 'forward', 'none']);
	assert.deepEqual([0, 1, 2, 3, 4, 5].map(buttonBit), [1, 4, 2, 8, 16, 0]);
	assert.deepEqual([0, 1, 2, 4].map(draggedWith), ['none', 'left', 'right', 'middle']);
	assert.equal(wheelPixels(3, 0, 600), 3);
	assert.equal(wheelPixels(3, 1, 600), 120);
	assert.equal(wheelPixels(-1, 2, 600), -600);
});

test('a point is in pixels of the picture, however it is drawn', () => {
	const box = { left: 100, top: 50, width: 400, height: 300 };
	const picture = { width: 800, height: 600 };
	assert.deepEqual(picturePoint({ clientX: 300, clientY: 200 }, box, picture), { x: 400, y: 300 });
	assert.deepEqual(picturePoint({ clientX: 0, clientY: 999 }, box, picture), { x: 0, y: 600 });
	assert.deepEqual(picturePoint({ clientX: 300, clientY: 200 }, { ...box, width: 0, height: 0 }, picture), { x: 0, y: 0 });
});

test('limits what is pasted by its bytes', () => {
	assert.equal(tooLongToPaste('a'.repeat(MAX_PASTE)), false);
	assert.equal(tooLongToPaste('a'.repeat(MAX_PASTE + 1)), true);
	assert.equal(tooLongToPaste('é'.repeat(MAX_PASTE / 2 + 1)), true);
});

test('a picture becomes a data URL of a JPEG, whatever its length', () => {
	const bytes = Uint8Array.from({ length: 100_000 }, (_, i) => i % 251);
	const url = jpegURL(bytes);
	assert.ok(url.startsWith('data:image/jpeg;base64,'));
	assert.deepEqual(new Uint8Array(Buffer.from(url.slice(url.indexOf(',') + 1), 'base64')), bytes);
});

test('addresses', () => {
	assert.equal(shownAddress('about:blank'), '');
	assert.equal(shownAddress(undefined), '');
	assert.equal(shownAddress('http://localhost/'), 'http://localhost/');
	assert.ok(isWebAddress('HTTPS://example.test/'));
	for (const address of ['', 'about:blank', 'file:///etc/passwd', 'chrome://settings', 'data:text/html,x']) {
		assert.equal(isWebAddress(address), false, address);
	}
});
