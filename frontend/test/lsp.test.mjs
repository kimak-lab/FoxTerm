import { Text } from '@codemirror/state';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { appendText, counts, offsetOf, positionOf, rangeOf, serverFor } from '../src/lib/domain/lsp.ts';
import { codePoint } from '../src/lib/domain/viewer.ts';

const doc = Text.of(['const a = 1;', '', '😀 x']);
const problem = (line, column, endLine, endColumn, severity = 'error') => ({
	line,
	column,
	endLine,
	endColumn,
	severity,
	message: 'm',
	source: ''
});

test('places are counted from 1, in UTF-16 code units, and stay inside the text', () => {
	assert.deepEqual(positionOf(doc, 0), { line: 1, column: 1 });
	assert.deepEqual(positionOf(doc, doc.line(3).from + 3), { line: 3, column: 4 });
	assert.equal(offsetOf(doc, { line: 3, column: 4 }), doc.line(3).from + 3);
	// The text can have become shorter since the server saw it.
	assert.equal(offsetOf(doc, { line: 9, column: 1 }), doc.length);
	assert.equal(offsetOf(doc, { line: 1, column: 1000 }), 12);
	assert.equal(offsetOf(doc, { line: 0, column: -5 }), 0);
});

test('a problem underlines at least one character, if there is one', () => {
	assert.deepEqual(rangeOf(doc, problem(1, 7, 1, 8)), { from: 6, to: 7 });
	assert.deepEqual(rangeOf(doc, problem(1, 7, 1, 7)), { from: 6, to: 7 });
	assert.deepEqual(rangeOf(doc, problem(1, 13, 1, 13)), { from: 12, to: 12 });
	assert.deepEqual(rangeOf(doc, problem(2, 1, 2, 1)), { from: 13, to: 13 });
	// An end before the start, or past the end of the text.
	assert.deepEqual(rangeOf(doc, problem(1, 7, 1, 2)), { from: 6, to: 7 });
	assert.deepEqual(rangeOf(doc, problem(8, 1, 9, 1)), { from: doc.length, to: doc.length });
});

test('the errors and warnings are counted', () => {
	const list = ['error', 'error', 'warning', 'info', 'hint', 'something'].map((s) => problem(1, 1, 1, 2, s));
	assert.equal(counts(list).text, '3 errors, 1 warning, 2 notes');
	assert.equal(counts([]).text, 'No errors or warnings');
});

test('the server follows the ending of the name of the file', () => {
	const servers = [{ extensions: ['.go'] }, { extensions: ['.js', '.ts'] }];
	assert.equal(serverFor(servers, 'a/Main.GO'), servers[0]);
	assert.equal(serverFor(servers, 'x.d.ts'), servers[1]);
	assert.equal(serverFor(servers, 'go.mod'), undefined);
	assert.equal(serverFor(undefined, 'main.go'), undefined);
});

/** What appendText puts into its parent: texts as strings, and marks as objects. */
function rendered(text) {
	const nodes = [];
	appendText(
		{ appendChild: (node) => nodes.push(node) },
		text,
		(code) => ({ mark: codePoint(code) }),
		// Only text can be made: anything else that is asked of the document fails.
		{ createTextNode: (value) => value }
	);
	return nodes;
}

test('markup from a server stays text', () => {
	// A doc comment with a style element once hid the whole window.
	const hostile = '<style>*{display:none}</style><img src=x onerror=alert(1)>\n<script>alert(2)</script> &amp; `[x](y)`';
	assert.deepEqual(rendered(hostile), [hostile]);
});

test('characters that cannot be seen are marked in texts from a server', () => {
	assert.deepEqual(rendered('a\u202Egnp\r\nb\tc\u00A0'), ['a', { mark: 'U+202E' }, 'gnp\nb\tc', { mark: 'U+00A0' }]);
});

test('the page makes no HTML from a string', () => {
	const src = new URL('../src/', import.meta.url);
	const names = readdirSync(src, { recursive: true })
		.map((name) => name.replaceAll('\\', '/'))
		.filter((name) => /\.(ts|js|svelte)$/.test(name));
	assert.ok(names.includes('lib/infra/editor.ts'));
	for (const name of names) {
		const found = readFileSync(new URL(name, src), 'utf8').match(
			/\b(innerHTML|outerHTML|insertAdjacentHTML|createContextualFragment|DOMParser|setHTMLUnsafe|srcdoc)\b|\{@html\b/
		);
		assert.equal(found?.[0], undefined, name);
	}
});
