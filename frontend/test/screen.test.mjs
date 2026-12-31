import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addInput, clipboardProblem, controlText, decoderProblem, drawnSize, failures, leavesScreen, moveText, notches, partOf, pressAll, readScreenMessage, remoteKey, SHORTCUTS } from '../src/lib/domain/screen.ts';

const text = (value) => new Uint8Array([0, ...new TextEncoder().encode(typeof value === 'string' ? value : JSON.stringify(value))]);

test('reads the messages of the app', () => {
	// In the middle of a larger buffer, as a view of it.
	const whole = new Uint8Array([9, 9, 1, 1, 0x07, 0x80, 0x04, 0x38, 5, 6, 7]);
	const picture = readScreenMessage(whole.subarray(2));
	assert.deepEqual({ ...picture, data: [...picture.data] }, { type: 'picture', key: true, width: 1920, height: 1080, data: [5, 6, 7] });
	assert.equal(readScreenMessage(new Uint8Array([1, 0, 0, 1, 0, 1, 4])).key, false);
	assert.deepEqual(readScreenMessage(text({ type: 'delay', delay: 3 })), { type: 'delay', delay: 3 });
	assert.deepEqual(readScreenMessage(text({ type: 'keys', got: true })), { type: 'keys', got: true });
	for (const bad of [new Uint8Array(), new Uint8Array([1, 1, 0, 0, 0, 0]), new Uint8Array([2, 1]), text('{'), text('null'), text({ type: 'x' })]) {
		assert.equal(readScreenMessage(bad), undefined);
	}
});

test('only joins moves and turns of the wheel that follow each other', () => {
	const list = [];
	for (const input of [
		{ kind: 'move', x: 0.1, y: 0 },
		{ kind: 'move', x: 0.2, y: 0 },
		{ kind: 'button', button: 0, down: true },
		{ kind: 'move', x: 0.3, y: 0 },
		{ kind: 'wheel', x: 0, y: 1 },
		{ kind: 'wheel', x: 1, y: 2 },
		{ kind: 'key', key: 'KeyA', down: true },
		{ kind: 'key', key: 'KeyA', down: true }
	])
		addInput(list, input);
	assert.deepEqual(list, [
		{ kind: 'move', x: 0.2, y: 0 },
		{ kind: 'button', button: 0, down: true },
		{ kind: 'move', x: 0.3, y: 0 },
		{ kind: 'wheel', x: 1, y: 3 },
		{ kind: 'key', key: 'KeyA', down: true },
		{ kind: 'key', key: 'KeyA', down: true }
	]);
});

test('finds the place on the screen', () => {
	const box = { left: 100, top: 50, width: 400, height: 200 };
	assert.deepEqual(partOf({ clientX: 300, clientY: 100 }, box), { x: 0.5, y: 0.25 });
	assert.deepEqual(partOf({ clientX: 0, clientY: 900 }, box), { x: 0, y: 1 });
	assert.deepEqual(partOf({ clientX: 1, clientY: 1 }, { left: 0, top: 0, width: 0, height: 0 }), { x: 0, y: 0 });
	assert.equal(notches(-200), -2);
});

test('fits the screen into the window, or keeps its size', () => {
	const picture = { width: 1920, height: 1080 };
	assert.deepEqual(drawnSize(picture, { width: 960, height: 900 }, true, 2), { width: 960, height: 540 });
	assert.deepEqual(drawnSize(picture, { width: 3840, height: 1080 }, true, 1), { width: 1920, height: 1080 });
	assert.deepEqual(drawnSize(picture, { width: 100, height: 100 }, false, 2), { width: 960, height: 540 });
	assert.deepEqual(drawnSize({ width: 0, height: 0 }, { width: 100, height: 100 }, true, 1), { width: 0, height: 0 });
});

test('lets go of the keys of a shortcut in the other order', () => {
	assert.deepEqual(
		pressAll(['AltLeft', 'Tab']).map((i) => `${i.key} ${i.down}`),
		['AltLeft true', 'Tab true', 'Tab false', 'AltLeft false']
	);
	assert.ok(SHORTCUTS.some((s) => s.label === 'Super') && SHORTCUTS.some((s) => s.label === 'Alt+Tab'));
	assert.ok(leavesScreen({ ctrlKey: true, altKey: true, shiftKey: true, code: 'KeyX' }));
	assert.ok(!leavesScreen({ ctrlKey: true, altKey: false, shiftKey: true, code: 'KeyX' }));
});

test('sends the Super key only if the desktop does not act on it', () => {
	assert.equal(remoteKey('OSLeft', true), 'MetaLeft');
	assert.equal(remoteKey('OSRight', true), 'MetaRight');
	assert.equal(remoteKey('OSLeft', false), '');
	assert.equal(remoteKey('KeyA', false), 'KeyA');
	assert.equal(remoteKey('MetaLeft', false), 'MetaLeft');
});

test('says who has control', () => {
	const viewers = [
		{ id: 'a', person: { id: 'owner', name: '' }, device: 'Laptop', you: true },
		{ id: 'b', person: { id: 'owner', name: '' }, device: 'Mini', you: false }
	];
	const info = { kind: 'screen', canControl: true, viewers };
	assert.equal(controlText(info), 'Nobody has control');
	assert.equal(controlText({ ...info, canControl: false }), 'View only');
	assert.equal(controlText({ ...info, holder: 'a' }), 'You have control');
	assert.equal(controlText({ ...info, holder: 'b' }), 'Mini has control');
	assert.equal(controlText({ ...info, holder: 'gone' }), 'Nobody has control');
});

test('gives up on a decoder that keeps failing', () => {
	const tooMany = failures(3, 1000);
	assert.deepEqual([tooMany(0), tooMany(500), tooMany(1400), tooMany(1450)], [false, false, false, true]);
});

test('names a package only if there is no decoder', () => {
	assert.match(decoderProblem(new Error('no VideoDecoder'), false), /WebKitGTK 2\.44/);
	assert.match(decoderProblem(new DOMException('No decoder found for codec vp8', 'NotSupportedError'), true), /gstreamer1\.0-plugins-good/);
	assert.equal(decoderProblem(new DOMException('Decode error', 'EncodingError'), true), 'This computer cannot show the video: Decode error');
	assert.equal(decoderProblem(new DOMException('', 'EncodingError'), true), 'This computer cannot show the video: EncodingError');
});

test('says why nothing can be copied between the two computers', () => {
	const info = { kind: 'screen', canControl: true, viewers: [] };
	for (const clipboard of [undefined, '', 'on', 'something new']) assert.equal(clipboardProblem({ ...info, clipboard }, 'Mini'), '');
	assert.match(clipboardProblem({ ...info, clipboard: 'off' }, 'Mini'), /turned off on Mini/);
	assert.match(clipboardProblem({ ...info, clipboard: 'not-allowed' }, 'Mini'), /set up the screen again on Mini/);
	assert.match(clipboardProblem({ ...info, clipboard: 'old' }, 'Mini'), /update FoxTerm on Mini/);
});

test('says which files are copied where', () => {
	const move = { id: 1, toHost: true, count: 1, size: 5_400_000_000, done: 0, asks: true };
	assert.equal(moveText(move, 'Mini'), 'Copy 1 file (5.4 GB) to Mini?');
	assert.equal(moveText({ ...move, toHost: false, asks: false, count: 12, done: 999, size: 25_000 }, 'Mini'), 'Copying 12 files from Mini: 999 bytes of 25 KB');
	assert.equal(readScreenMessage(new TextEncoder().encode('\0{"type":"moves"}'))?.type, 'moves');
});
