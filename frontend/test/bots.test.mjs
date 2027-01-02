import assert from 'node:assert/strict';
import test from 'node:test';
import {
	answerOf,
	chatToOpen,
	decidedText,
	didText,
	differences,
	doingText,
	examples,
	failureText,
	finishName,
	firstPlace,
	freeName,
	localText,
	merged,
	modes,
	movesOf,
	openRequests,
	patchRows,
	requestSummary,
	requestTitle,
	rowsOf,
	sortBots,
	stateText,
	syncText,
	tidyName,
	toolsText,
	turnsOf,
	waitingMessages
} from '../src/lib/domain/bots.ts';
import { useLocale } from '../src/lib/domain/i18n/index.ts';

const chat = (id, more = {}) => ({ id, updated: '2027-01-01T10:00:00Z', status: 'idle', ...more });
const bot = (name, more = {}) => ({ id: name, name, status: 'idle', created: '2026-12-01T10:00:00Z', chats: [], ...more });
const used = (id, tool) => ({ id, kind: 'used', tool: { action: 'command', name: 'Bash', detail: 'npm test', state: 'done', ...tool } });

test('what is typed becomes a name that the app accepts', () => {
	for (const [typed, name] of [
		['Reviewer Kode', 'reviewer-kode'],
		['  Tester', 'tester'],
		['Café_2.0', 'cafe-2-0'],
		['--a--b', 'a-b'],
		['Ünï!@#', 'uni'],
		['日本', ''],
		['x'.repeat(50), 'x'.repeat(32)]
	])
		assert.equal(tidyName(typed), name, typed);
	// The hyphen has to stay while the next word is typed.
	assert.equal(tidyName('reviewer '), 'reviewer-');
	assert.equal(finishName('reviewer '), 'reviewer');
	assert.equal(freeName('tester', []), 'tester');
	assert.equal(freeName('tester', ['tester', 'tester-2']), 'tester-3');
	for (const x of examples()) assert.equal(finishName(x.name), x.name);
});

test('the bots that wait for the user come first, then the ones used last', () => {
	const old = bot('old', { chats: [chat('a', { updated: '2026-12-30T10:00:00Z' })] });
	const now = bot('now', { chats: [chat('b')] });
	const asks = bot('asks', { status: 'asking', chats: [chat('c', { updated: '2026-12-29T10:00:00Z' })] });
	const unused = bot('unused');
	assert.deepEqual(
		sortBots([unused, old, now, asks]).map((b) => b.name),
		['asks', 'now', 'old', 'unused']
	);
	assert.equal(chatToOpen(bot('x', { chats: [chat('last'), chat('waits', { status: 'asking' })] })).id, 'waits');
	assert.equal(chatToOpen(now).id, 'b');
	assert.equal(chatToOpen(bot('x', { chats: null })), undefined);
	assert.equal(stateText('asking', chat('a')), 'Needs you');
	assert.equal(stateText('idle', chat('a', { failed: true })), 'Failed');
	assert.equal(stateText('idle'), '');
});

test('tools that follow each other are one row', () => {
	const open = { id: 6, kind: 'permission', request: { state: 'open' } };
	const items = [{ id: 1, kind: 'asked' }, used(2), used(3), { id: 4, kind: 'said' }, used(5), open];
	assert.deepEqual(
		rowsOf(items).map((r) => [r.kind, r.id, r.items?.length]),
		[
			['item', 1, undefined],
			['tools', 2, 2],
			['item', 4, undefined],
			['tools', 5, 1]
		]
	);
	// It is shown where the user writes, and stays in the chat once it is answered.
	assert.deepEqual(openRequests(items), [open]);
	assert.equal(rowsOf([{ ...open, request: { state: 'allowed' } }]).length, 1);
});

test('a turn is a message with all that the bot did for it', () => {
	const asked = (id) => ({ id, kind: 'asked', text: 'x' });
	const said = (id, text) => ({ id, kind: 'said', text });
	const decided = (id) => ({ id, kind: 'permission', request: { state: 'allowed' } });
	const turns = turnsOf([asked(1), said(2, 'First.'), used(3), decided(4), used(5), said(6, 'Then.'), asked(7), { id: 8, kind: 'note', why: 'limit' }]);
	assert.deepEqual(
		turns.map((turn) => [turn.id, turn.asked?.id, turn.blocks.map((b) => [b.kind, b.id, b.rows?.length])]),
		[
			[1, 1, [['item', 2, undefined], ['work', 3, 3], ['item', 6, undefined]]],
			[7, 7, [['item', 8, undefined]]]
		]
	);
	assert.equal(answerOf(turns[0]), 'First.\n\nThen.');
	assert.equal(answerOf(turns[1]), '');
	// A bot that says something first has a turn too.
	assert.deepEqual(turnsOf([said(1, 'x')]).map((turn) => [turn.id, turn.asked, turn.blocks.length]), [[1, undefined, 1]]);
	assert.deepEqual(turnsOf([]), []);
});

test('what the tools did', () => {
	const tool = (action, more = {}) => ({ action, name: 'x', detail: 'x', state: 'done', ...more });
	assert.equal(toolsText([tool('read'), tool('read'), tool('command')]), 'Read 2 files, ran 1 command');
	assert.equal(toolsText([tool('edit', { changes: [{}, {}] })]), 'Changed 2 files');
	assert.equal(toolsText([tool('command', { state: 'denied' })]), '1 was not allowed');
	assert.equal(toolsText([tool('read'), tool('command', { state: 'stopped' })]), 'Read 1 file, 1 was stopped');
	assert.equal(toolsText([tool('something new')]), 'Used 1 other tool');
	assert.equal(doingText(tool('command', { detail: 'npm test\nsecond' })), 'Runs npm test');
	assert.equal(didText(tool('command')), 'Ran');
	for (const state of ['running', 'failed', 'denied', 'stopped']) assert.equal(didText(tool('command', { state })), '');
	assert.equal(doingText(tool('edit', { detail: '', changes: [{ path: 'a.go' }, { path: 'b.go' }] })), 'Changes a.go, b.go');
});

test('every request says what it is about', () => {
	assert.equal(requestTitle('tester', { action: 'command', name: 'Bash' }), 'tester wants to run a command');
	assert.equal(requestTitle('tester', { action: 'edit', name: 'Edit', changes: [{}] }), 'tester wants to change a file');
	assert.equal(requestTitle('tester', { action: 'edit', name: 'Edit', changes: [{}, {}] }), 'tester wants to change files');
	assert.equal(requestTitle('tester', { action: 'other', name: 'wiki_write' }), 'tester wants to use wiki_write');
	assert.equal(requestSummary({ text: '', name: 'Edit', changes: [{ path: 'a' }] }), 'a');
	assert.equal(requestSummary({ text: 'one\ntwo', name: 'Bash' }), 'one');
	// Nothing but an answer of the user may read as permission.
	assert.equal(decidedText({ state: 'allowed' }), 'Allowed');
	for (const state of ['refused', 'expired', 'open', '']) assert.notEqual(decidedText({ state }), 'Allowed');
});

test('changes of a chat replace and add items in order', () => {
	const items = [{ id: 1 }, { id: 3, text: 'a' }];
	assert.deepEqual(merged(items, [{ id: 3, text: 'ab' }, { id: 4 }]), [{ id: 1 }, { id: 3, text: 'ab' }, { id: 4 }]);
	assert.deepEqual(merged(items, [{ id: 2 }]).map((i) => i.id), [1, 2, 3]);
	assert.deepEqual(merged([], [{ id: 1 }]), [{ id: 1 }]);
	assert.deepEqual(items, [{ id: 1 }, { id: 3, text: 'a' }]);
});

test('a diff shows each of its lines', () => {
	assert.deepEqual(patchRows('@@ -1,2 +1,2 @@\n same\n-old\n+new\n\\ No newline at end of file\n'), [
		{ kind: 'part', text: '@@ -1,2 +1,2 @@' },
		{ kind: 'same', text: 'same' },
		{ kind: 'removed', text: 'old' },
		{ kind: 'added', text: 'new' },
		{ kind: 'part', text: '\\ No newline at end of file' }
	]);
	// The header of a file is not a change of a line.
	assert.deepEqual(patchRows('--- a\n+++ b\n@@ -1 +1 @@\n-x').map((r) => r.kind), ['part', 'part', 'part', 'removed']);
	assert.deepEqual(patchRows('+only\n-this').map((r) => r.kind), ['added', 'removed']);
});

test('a new chat works in the project on display, if the bot can reach it', () => {
	const local = [{ id: 'a' }, { id: 'b' }];
	assert.equal(firstPlace(local, { id: 'b' }), 'b');
	assert.equal(firstPlace(local, { id: 'pc:b' }), '');
	assert.equal(firstPlace(local), '');
});

test('the strict mode comes first, and Codex says that it also runs commands', () => {
	for (const kind of ['claude', 'codex']) assert.deepEqual(modes(kind).map((m) => m.value), ['manual', 'acceptEdits']);
	assert.match(modes('codex')[1].label, /run commands/);
	assert.doesNotMatch(modes('claude')[1].label, /run/);
});

test('the texts are there in Indonesian', () => {
	useLocale(() => 'id');
	try {
		assert.equal(toolsText([{ action: 'read', state: 'done' }, { action: 'command', state: 'done' }]), 'Membaca 1 file, menjalankan 1 perintah');
		assert.match(failureText('limit', 'Codex'), /kuota/);
		assert.match(examples()[0].role, /^Tinjau/);
	} finally {
		useLocale(() => 'en');
	}
});

test('messages to and from terminals are shown as such', () => {
	const ask = { action: 'message', name: 'foxterm: send_message', to: 'shop/fix', text: 'Fix the test\nin a.go', state: 'allowed' };
	assert.equal(requestTitle('boss', ask), 'boss wants to send a message to shop/fix');
	assert.equal(requestSummary(ask), 'shop/fix: Fix the test');
	assert.equal(toolsText([{ action: 'message', state: 'done' }, { action: 'message', state: 'done' }]), 'Sent 2 messages');
	assert.equal(didText({ action: 'message', state: 'done' }), 'Wrote to');

	// An answer that comes while the bot works does not begin another turn.
	const items = [{ id: 1, kind: 'asked' }, { id: 2, kind: 'heard', from: 'shop/fix' }, { id: 3, kind: 'said', text: 'Good' }, { id: 4, kind: 'heard', waiting: true }];
	const turns = turnsOf(items);
	assert.equal(turns.length, 1);
	assert.deepEqual(turns[0].blocks.map((b) => b.item.kind), ['heard', 'said', 'heard']);
	assert.equal(answerOf(turns[0]), 'Good');
	assert.deepEqual(waitingMessages(items).map((i) => i.id), [4]);
});

test('the chat says where the user has gone on with it', () => {
	const asked = (id, computer) => ({ id, kind: 'asked', text: 'x', ...(computer && { computer }) });
	const moves = (...items) => [...movesOf(turnsOf(items))];
	assert.deepEqual(moves(asked(1, 'office'), asked(2, 'office')), []);
	// One from before FoxTerm noted it is not another computer.
	assert.deepEqual(moves(asked(1), asked(2, 'office'), asked(3, 'laptop'), asked(4, 'laptop'), asked(5), asked(6, 'office')), [
		[3, 'laptop'],
		[6, 'office']
	]);
});

test('what is different about the code is told before the user goes on', () => {
	const compare = (before, here) => differences({ before: { computer: 'office', work: before }, here: { computer: 'laptop', work: here } }, 'office');
	assert.deepEqual(compare({ commit: 'abc' }, { commit: 'abc' }), []);
	assert.deepEqual(compare({}, { commit: 'abc' }), []);
	assert.deepEqual(compare({ commit: 'abc', changed: true }, { commit: 'def' }).length, 2);
	assert.match(compare({ commit: '0123456789abcdef' }, { commit: 'def' })[0], /01234567 on office, and def here/);
});

test('a chat says why the other computers do not have it', () => {
	const sync = (more) => ({ on: true, account: 'a', problem: '', text: '', unsent: 0, ...more });
	assert.equal(localText(chat('a', { unsent: true, local: '', computer: '' }), sync(), 's'), '', 'it is on its way');
	assert.match(localText(chat('a', { unsent: true, local: '', computer: '' }), sync({ problem: 'silent' }), 's'), /^Not on .* s does not answer/);
	assert.match(localText(chat('a', { unsent: true, local: 'server', computer: '' }), sync(), 's'), /another server/);
	assert.equal(localText(chat('a', { unsent: true, local: 'server', computer: '' }), sync({ on: false }), 's'), '');
	for (const problem of ['silent', 'signed-out', 'old', 'full', 'refused']) assert.ok(syncText(sync({ problem }), 's'));
	assert.equal(stateText('idle', chat('a', { busy: true })), 'Working…');
});
