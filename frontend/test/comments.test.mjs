import assert from 'node:assert/strict';
import test from 'node:test';
import { commentsLabel, groupThreads, MAX_QUOTE, quoteOf, textPieces, writerName } from '../src/lib/domain/comments.ts';

const links = (text) => textPieces(text).filter((p) => p.kind === 'link');

test('markup is text', () => {
	const text = '<img src=x onerror=alert(1)> <a href="javascript:alert(1)">x</a>';
	assert.deepEqual(textPieces(text), [{ kind: 'text', text }]);
});

test('only web addresses are links, as they are opened', () => {
	assert.deepEqual(textPieces('See https://example.com/a?b=1.\nAnd (http://localhost:5173)'), [
		{ kind: 'text', text: 'See ' },
		{ kind: 'link', text: 'https://example.com/a?b=1', url: 'https://example.com/a?b=1' },
		{ kind: 'text', text: '.\nAnd (' },
		{ kind: 'link', text: 'http://localhost:5173', url: 'http://localhost:5173/' },
		{ kind: 'text', text: ')' }
	]);
	for (const text of ['javascript:alert(1)', 'file:///etc/passwd', 'https://google.com@evil.example/', 'http://']) {
		assert.equal(links(text).length, 0, text);
	}
	// Where it leads is shown, not what only looks like it.
	const [lookalike] = links('https://\u0430pple.com/');
	assert.equal(lookalike.text, lookalike.url);
	assert.match(lookalike.url, /^https:\/\/xn--/);
});

test('hidden characters are marked, and an address with one is not a link', () => {
	assert.deepEqual(textPieces('a\u202Eb\tc\nd\u200B'), [
		{ kind: 'text', text: 'a' },
		{ kind: 'mark', text: 'U+202E' },
		{ kind: 'text', text: 'b\tc\nd' },
		{ kind: 'mark', text: 'U+200B' }
	]);
	assert.equal(links('https://exam\u200Bple.com').length, 0);
});

test('a quote is a selection without blank lines around it, up to the limit', () => {
	assert.deepEqual(quoteOf('\n\n  total := 0   \r\n}\n  \n'), { quote: '  total := 0\n}', cut: false });
	assert.deepEqual(quoteOf('   \n '), { quote: '', cut: false });
	const long = quoteOf('😀'.repeat(MAX_QUOTE + 5));
	assert.equal(Array.from(long.quote).length, MAX_QUOTE);
	assert.ok(long.cut);
});

test('threads are grouped, and writers are named', () => {
	const threads = [{ id: 'a' }, { id: 'b', resolved: true }, { id: 'c' }];
	const { open, resolved } = groupThreads(threads);
	assert.deepEqual([open.map((t) => t.id), resolved.map((t) => t.id)], [['a', 'c'], ['b']]);
	assert.equal(writerName({ person: { id: 'owner' }, device: 'Laptop' }, 'desktop'), 'Laptop');
	assert.equal(writerName({ person: { id: 'r', name: 'Rani' }, device: 'PC' }, ''), 'Rani');
	assert.equal(writerName({ person: { id: 'owner' } }, 'desktop'), 'desktop');
	assert.equal(writerName({ person: { id: 'owner' }, you: true }, ''), 'This computer (you)');
	assert.equal(commentsLabel('api', 0), 'Comments on api');
	assert.equal(commentsLabel('api', 2), 'Comments on api, 2 not resolved');
});
