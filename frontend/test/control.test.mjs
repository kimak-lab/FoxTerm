import assert from 'node:assert/strict';
import { test } from 'node:test';
import { controlChoice, controlText, newsText } from '../src/lib/domain/control.ts';

const owner = { id: 'owner' };
const rani = { id: 'rani', name: 'Rani' };

test('who has control, and what the user can do about it', () => {
	for (const [control, text, choice] of [
		[{ holder: rani }, 'Rani has control.', 'ask'],
		[{ holder: owner }, 'The owner has control.', 'ask'],
		[{ holder: rani, mayTake: true }, 'Rani has control.', 'take'],
		[{ holder: rani, asked: true }, 'Rani has control. You have asked for it.', undefined],
		[{ holder: owner, yours: true, request: 'r', asker: rani }, 'Rani asks for control.', 'answer']
	]) {
		assert.equal(controlText({ terminal: 't', ...control }), text);
		assert.equal(controlChoice({ terminal: 't', ...control }), choice);
	}
});

test('what has happened', () => {
	const said = (kind, by) => newsText({ terminal: 't', kind, by });
	assert.equal(said('taken', owner), 'The owner took control.');
	assert.equal(said('given', rani), 'Rani gave you control.');
	assert.equal(said('kept', rani), 'Rani keeps control.');
	assert.equal(said('free', rani), 'Rani no longer has control. You can type.');
	assert.equal(said('send-asked', rani), 'Rani asks you to send the shared draft.');
	assert.equal(said('later', rani), '');
});

test('a name with markup stays text', () => {
	assert.equal(controlText({ terminal: 't', holder: { id: 'x', name: '<img onerror=alert(1)>' } }), '<img onerror=alert(1)> has control.');
});
