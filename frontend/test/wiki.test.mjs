import assert from 'node:assert/strict';
import test from 'node:test';
import { above, diffOf, hasSecret, linkOf, linkText, parentsFor, rowsOf, slug, step, within } from '../src/lib/domain/wiki.ts';

const page = (id, parent = '') => ({ id, parent, title: id.toUpperCase() });
const pages = [page('a'), page('b', 'a'), page('c', 'b'), page('d', 'a'), page('e')];
const ids = (list) => list.map((p) => p.id).join('');

test('the tree only has the pages below open ones', () => {
	assert.equal(rowsOf(pages, new Set()).map((r) => r.key).join(''), 'ae');
	const rows = rowsOf(pages, new Set(['a', 'b', 'e', 'gone']));
	assert.equal(rows.map((r) => r.key + r.level + (r.expanded ? '+' : r.dir ? '-' : '')).join(' '), 'a1+ b2+ c3 d2 e1');
	assert.deepEqual([rows[3].position, rows[3].count], [2, 2]);
	assert.equal(ids(above(pages, 'c')), 'ab');
	assert.deepEqual([...within(pages, 'a')], ['a', 'b', 'c', 'd']);
	assert.equal(above([page('x', 'y'), page('y', 'x')], 'x').length, 8, 'a circle ends');
});

test('a page moves among its siblings', () => {
	assert.deepEqual(step(pages, 'e', -1), { parent: '', before: 'a' });
	assert.equal(step(pages, 'e', 1), undefined);
	assert.deepEqual(step(pages, 'b', 1), { parent: 'a', before: '' });
	assert.equal(step(pages, 'b', -1), undefined);
	const list = [page('1'), page('2'), page('3')];
	assert.deepEqual(step(list, '1', 1), { parent: '', before: '3' });
	assert.equal(step(list, 'x', 1), undefined);
});

test('a page only goes where it is allowed to', () => {
	assert.equal(ids(parentsFor(pages, 'b')), 'ade');
	const deep = ['1', '2', '3', '4', '5', '6', '7', '8'].map((id, i, all) => page(id, all[i - 1]));
	assert.equal(ids(parentsFor([...deep, page('x'), page('y', 'x')], 'x')), '123456');
	assert.equal(ids(parentsFor([...deep, page('x')], 'x')), '1234567');
});

test('only some links can be followed', () => {
	const id = 'A'.repeat(26);
	assert.deepEqual(linkOf(`wiki:${id}`), { page: id, part: '' });
	assert.deepEqual(linkOf(`wiki:${id}#caf%C3%A9`), { page: id, part: 'café' });
	assert.deepEqual(linkOf('#top'), { part: 'top' });
	assert.deepEqual(linkOf('https://example.com/a b'), { url: 'https://example.com/a%20b' });
	assert.deepEqual(linkOf('mailto:a@example.com'), { url: 'mailto:a@example.com' });
	for (const bad of ['javascript:alert(1)', 'JaVaScRiPt:alert(1)', 'java\nscript:alert(1)', ' javascript:x', 'data:text/html,x', 'file:///etc/passwd', 'vscode://x', 'wiki:../../x', 'wiki:', '#', '', 'x.md', '//example.com', 'blob:https://x', 'view-source:https://x'])
		assert.equal(linkOf(bad), undefined, bad);
});

test('headings and titles become parts of links', () => {
	assert.equal(slug(' How to: Deploy (v2)! '), 'how-to-deploy-v2');
	assert.equal(slug('Kata É 日本'), 'kata-é-日本');
	assert.equal(linkText('a [b] *c*'), 'a \\[b\\] \\*c\\*');
});

test('a difference has some lines around it', () => {
	const lines = Array.from({ length: 20 }, (_, i) => `${i}`);
	const after = [...lines];
	after[10] = 'new';
	const show = (rows) => rows.map((r) => (r.kind === 'gap' ? `(${r.count})` : { same: ' ', added: '+', removed: '-' }[r.kind] + r.text)).join('|');
	assert.equal(show(diffOf(lines.join('\n'), after.join('\n'), 1)), '(9)| 9|-10|+new| 11|(8)');
	assert.deepEqual(diffOf('same', 'same'), []);
	assert.equal(show(diffOf('', 'a\n')), '+a|+');
	assert.equal(show(diffOf('a', '')), '-a');
	after[12] = 'x';
	assert.equal(show(diffOf(lines.join('\n'), after.join('\n'), 1)), '(9)| 9|-10|+new| 11|-12|+x| 13|(6)');
	after[0] = 'first';
	assert.equal(show(diffOf(lines.join('\n'), after.join('\n'), 1)), '-0|+first| 1|(7)| 9|-10|+new| 11|-12|+x| 13|(6)');
});

test('passwords and keys are noticed', () => {
	for (const s of ['-----BEGIN OPENSSH PRIVATE KEY-----', 'AKIAIOSFODNN7EXAMPLE', `ghp_${'a1'.repeat(18)}`, 'password: hunter2hunter', '**Password**: `s3cretpass`', 'API_KEY=abcdef123456', 'postgres://user:pa55word@db/x', 'kata sandi: rahasia123'])
		assert.ok(hasSecret(s), s);
	for (const s of ['password: <ask Rani>', 'PASSWORD=$PASSWORD', 'the password is in the vault', 'token: see the vault', 'https://example.com/a:b@c', 'postgres://user:$PASSWORD@db', 'Secret: ********', 'password: '])
		assert.ok(!hasSecret(s), s);
});
