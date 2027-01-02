import assert from 'node:assert/strict';
import test from 'node:test';
import { plainText } from '../src/lib/domain/markdown.ts';
import { colorize, parseMarkdown } from '../src/lib/infra/markdown.ts';
import { work } from './work.mjs';

/** Everything in one line, to compare. */
const inline = (list) =>
	list
		.map((i) =>
			i.type === 'text' ? i.text : i.type === 'break' ? '⏎' : i.type === 'code' ? `code(${i.text})` : i.type === 'image' ? `image(${i.address})(${i.text})` : i.type === 'link' ? `link(${i.address})(${inline(i.children)})` : `${i.type}(${inline(i.children)})`
		)
		.join('');
const show = (b) => {
	switch (b.type) {
		case 'heading':
			return `h${b.level}#${b.slug}(${inline(b.children)})`;
		case 'paragraph':
			return `p(${inline(b.children)})`;
		case 'code':
			return `pre:${b.language}(${b.text})`;
		case 'html':
			return `html(${b.text})`;
		case 'quote':
			return `quote(${b.blocks.map(show).join(' ')})`;
		case 'list':
			return `${b.ordered ? `ol${b.start}` : 'ul'}(${b.items.map((i) => (i.done === undefined ? '' : i.done ? '[x]' : '[ ]') + i.blocks.map(show).join(' ')).join('; ')})`;
		case 'table':
			return `table:${b.align.map((a) => a ?? '-').join()}(${[b.head, ...b.rows].map((r) => r.map(inline).join('|')).join(' / ')})`;
		default:
			return b.type;
	}
};
const is = (source, want) => assert.equal(parseMarkdown(source).map(show).join(' '), want, source);

test('Markdown becomes blocks', () => {
	is('# One *two*\n\n# One two\n\nTitle\n===\n', 'h1#one-two(One em(two)) h1#one-two-1(One two) h1#title(Title)');
	is('a\nb  \nc\\\nd', 'p(a\nb⏎c⏎d)');
	is('**a _b_** ~~c~~ `` d`e `` \\*x\\* &amp; &#65; &bogus;', 'p(strong(a em(b)) strike(c) code(d`e) *x* & A &bogus;)');
	is('- a\n  - b\n    1. c\n- [x] d\n- [ ] e **f**', 'ul(p(a) ul(p(b) ol1(p(c))); [x]p(d); [ ]p(e strong(f)))');
	is('3. a\n4. b', 'ol3(p(a); p(b))');
	is('> a\n> b\n>\n> > c\n', 'quote(p(a\n b) quote(p(c)))');
	is('```js title\nlet a;\n\nb\n```\n\n    in\n    two', 'pre:js(let a;\n\nb) pre:(in\ntwo)');
	is('> ```\n> a\n> b\n> ```', 'quote(pre:(a\nb))');
	is('| a | b |\n|:-:|--:|\n| 1 | |\n| | `x` | y |\n', 'table:center,right(a|b / 1| / |code(x))');
	is('a\n\n---\n\nb', 'p(a) rule p(b)');
	is('', '');
});

test('links have their address', () => {
	is('[a *b*](https://x.com "t") [c](<a b>) [d]() ![e](p.png)', 'p(link(https://x.com)(a em(b)) link(a b)(c) link()(d) image(p.png)(e))');
	is('[a][One] [one] [none] [x][none]\n\n[ONE]: https://x.com/1\n', 'p(link(https://x.com/1)(a) link(https://x.com/1)(one) [none] [x][none])');
	is('https://x.com/a www.x.com <https://y.com> a@x.com', 'p(link(https://x.com/a)(https://x.com/a) link(https://www.x.com)(www.x.com) link(https://y.com)(https://y.com) link(mailto:a@x.com)(a@x.com))');
	is('[a](x\\)y&amp;z)', 'p(link(x)y&z)(a))');
});

// PRD WIKI-11. There is nothing in the result that could become an element with a behavior.
test('HTML stays text', () => {
	is('<script>alert(1)</script>\n', 'html(<script>alert(1)</script>)');
	is('a <img src=x onerror=alert(1)> b', 'p(a <img src=x onerror=alert(1)> b)');
	is('<svg onload=alert(1)>\n', 'html(<svg onload=alert(1)>)');
	is('a <!-- b --> &lt;script&gt;', 'p(a <!-- b --> <script>)');
	is('[a](javascript:alert&#40;1&#41;)', 'p(link(javascript:alert(1))(a))');
	const known = new Set(['text', 'code', 'strong', 'em', 'strike', 'link', 'image', 'break', 'heading', 'paragraph', 'html', 'quote', 'list', 'table', 'rule']);
	const walk = (v) => {
		if (Array.isArray(v)) v.forEach(walk);
		else if (v && typeof v === 'object') {
			if ('type' in v) assert.ok(known.has(v.type), v.type);
			Object.values(v).forEach(walk);
		}
	};
	walk(parseMarkdown('<iframe src="x">\n\n<a href="javascript:x">y</a> ![x](javascript:y) <style>*{}</style>\n\n<?php x ?>\n'));
});

test('a page that is made to be slow or deep still opens', () => {
	const worked = work();
	for (const s of ['>'.repeat(20_000), '- '.repeat(5_000) + 'x', '['.repeat(20_000), '*'.repeat(20_000) + 'a', '**a '.repeat(20_000), '`'.repeat(9_999) + 'a'.repeat(100), '| a '.repeat(5_000) + '\n' + '|-'.repeat(5_000), '![['.repeat(9_000), '<'.repeat(50_000)]) parseMarkdown(s);
	const took = worked();
	assert.ok(took < 10_000, `${took} ms`);
	const big = '# Title\n\nSome *text* with a [link](https://x.com).\n\n- a\n- b\n\n'.repeat(4_300);
	const again = work();
	assert.ok(parseMarkdown(big).length > 10_000);
	const more = again();
	assert.ok(more < 2_000, `${more} ms`);
});

test('code gets colors only for a known language', async () => {
	const tokens = await colorize('const a = "b";\n', 'js');
	assert.equal(tokens.map((t) => t.text).join(''), 'const a = "b";\n');
	assert.equal(tokens.find((t) => t.text === 'const').kind, 'keyword');
	assert.equal(await colorize('x', 'no-such-language'), undefined);
	assert.equal(await colorize('x', ''), undefined);
	assert.equal(plainText([{ type: 'strong', children: [{ type: 'text', text: 'a' }] }, { type: 'break' }]), 'a ');
});
