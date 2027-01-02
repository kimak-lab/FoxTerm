import assert from 'node:assert/strict';
import { test } from 'node:test';
import { findPaths, pathLinks, projectPath, readLine } from '../src/lib/domain/paths.ts';
import { work } from './work.mjs';

/** What is recognised in a text, as "linked text -> path:line:column". */
const found = (text) =>
	findPaths(text).map(({ start, end, path, line, column }) =>
		[text.slice(start, end), '->', [path, line, column].filter((part) => part !== undefined).join(':')].join(' ')
	);

test('paths in the output of agents and tools', () => {
	const cases = {
		'see src/cart.ts:42 for it': ['src/cart.ts:42 -> src/cart.ts:42'],
		'a.ts:4:2': ['a.ts:4:2 -> a.ts:4:2'],
		'(a.ts:4)': ['a.ts:4 -> a.ts:4'],
		'(see src/a.ts:4).': ['src/a.ts:4 -> src/a.ts:4'],
		'"a b.ts"': ['a b.ts -> a b.ts', 'b.ts -> b.ts'],
		'open "a b.ts:4:2" now': ['a b.ts:4:2 -> a b.ts:4:2', 'b.ts:4:2 -> b.ts:4:2'],
		"'my dir/a.ts':7": ['my dir/a.ts\':7 -> my dir/a.ts:7', 'dir/a.ts -> dir/a.ts'],
		'`src/a.ts`(3,9)': ['src/a.ts`(3,9) -> src/a.ts:3:9', 'src/a.ts -> src/a.ts'],
		'C:\\x\\a.ts:4': ['C:\\x\\a.ts:4 -> C:\\x\\a.ts:4'],
		'src\\lib\\a.ts(4,2): error': ['src\\lib\\a.ts(4,2) -> src\\lib\\a.ts:4:2'],
		// tsc, plain and pretty
		"src/cart.ts(4,2): error TS2322: Type 'string'": ['src/cart.ts(4,2) -> src/cart.ts:4:2'],
		'src/cart.ts:4:2 - error TS2322': ['src/cart.ts:4:2 -> src/cart.ts:4:2'],
		// go vet and go build
		'vet: ./cart.go:4:2: undefined: x': ['./cart.go:4:2 -> ./cart.go:4:2'],
		'src/a.ts:42:const total = 0': ['src/a.ts:42 -> src/a.ts:42'],
		// Claude Code and Codex
		'● Update(src/cart.ts)': ['src/cart.ts -> src/cart.ts'],
		'● Read(src/my': ['src/my -> src/my'],
		'• Edited src/cart.ts (+3 -1)': ['src/cart.ts -> src/cart.ts'],
		'[cart](src/cart.ts)': ['src/cart.ts -> src/cart.ts'],
		// SvelteKit and similar folders
		'src/routes/(app)/+page.svelte:3': ['src/routes/(app)/+page.svelte:3 -> src/routes/(app)/+page.svelte:3'],
		'(app)/x/[slug]/+page.ts': ['(app)/x/[slug]/+page.ts -> (app)/x/[slug]/+page.ts'],
		'[id].tsx': ['[id].tsx -> [id].tsx'],
		'Makefile:12': ['Makefile:12 -> Makefile:12'],
		'Makefile(12)': ['Makefile(12) -> Makefile:12'],
		'.env and ~/.bashrc': ['.env -> .env', '~/.bashrc -> ~/.bashrc'],
		'lines a.ts:10-20': ['a.ts:10 -> a.ts:10'],
		'--config=vite.config.ts': ['vite.config.ts -> vite.config.ts'],
		'résumé/été.md, naïve.txt!': ['résumé/été.md -> résumé/été.md', 'naïve.txt -> naïve.txt']
	};
	for (const [text, want] of Object.entries(cases)) assert.deepEqual(found(text), want, text);
});

test('what is not taken for a path', () => {
	for (const text of [
		'just some words',
		'README and Makefile',
		'version 1.2.3 took 0.5s at 12:30:45',
		'http://localhost:5173/src/a.ts:4',
		'see https://example.com/a?file=src/b.ts and file:///etc/passwd',
		'git@github.com:org',
		'src/ ./ ../ / . ..',
		'x = y || z <tag> a?.b'
	]) {
		// Words that look like paths are fine as long as they stay words: Go finds no file.
		assert.deepEqual(found(text).filter((f) => /[/\\]|\.ts|passwd/.test(f.split(' -> ')[1])), [], text);
	}
	assert.deepEqual(findPaths("don't open it, isn't done"), []);
	assert.deepEqual(findPaths('a'.repeat(2000) + '/b.ts'), [], 'too long');
});

test('a long hostile line is read quickly', () => {
	const lines = [
		'('.repeat(8000) + 'a.ts' + ')'.repeat(8000),
		'"'.repeat(8000),
		"'a ".repeat(4000),
		'a.'.repeat(8000),
		'a:'.repeat(8000) + '://',
		'a.ts '.repeat(3000),
		'[x]('.repeat(3000)
	];
	const worked = work();
	for (const line of lines) findPaths(line);
	const took = worked();
	assert.ok(took < 1000, `${took} ms`);
});

const linux = { project: '/home/u/shop', cwd: '/home/u/shop', windows: false };
const windows = { project: 'C:\\Users\\u\\shop', cwd: 'C:\\Users\\u\\shop', windows: true };

test('Linux paths, relative to the project', () => {
	const cases = [
		['src/cart.ts', 'src/cart.ts'],
		['./src/cart.ts', 'src/cart.ts'],
		['src//lib/./a.ts', 'src/lib/a.ts'],
		['src/../a.ts', 'a.ts'],
		['/home/u/shop/src/cart.ts', 'src/cart.ts'],
		['../shop/a.ts', 'a.ts'],
		['a\\b.ts', 'a\\b.ts'],
		// Outside of the project.
		['../other/a.ts'],
		['../../../../../etc/passwd'],
		['src/../../../etc/passwd'],
		['/etc/passwd'],
		['/home/u/shop-2/a.ts'],
		['/home/u/shop/../a.ts'],
		['/home/u/SHOP/a.ts'],
		['/home/u/shop'],
		['.'],
		['~/shop/a.ts'],
		['~'],
		['C:\\x\\a.ts'],
		['C:/x/a.ts']
	];
	for (const [path, want] of cases) assert.equal(projectPath(path, linux), want, path);
});

test('paths from a terminal in a folder below or beside the project', () => {
	assert.equal(projectPath('a.ts', { ...linux, cwd: '/home/u/shop/web' }), 'web/a.ts');
	assert.equal(projectPath('../a.ts', { ...linux, cwd: '/home/u/shop/web' }), 'a.ts');
	assert.equal(projectPath('a.ts', { ...linux, cwd: '/home/u/elsewhere' }), undefined);
	assert.equal(projectPath('../shop/a.ts', { ...linux, cwd: '/home/u/elsewhere' }), 'a.ts');
	assert.equal(projectPath('etc/hosts', { ...linux, project: '/' }), 'home/u/shop/etc/hosts');
});

test('Windows paths, relative to the project', () => {
	const cases = [
		['src\\cart.ts', 'src/cart.ts'],
		['src/cart.ts', 'src/cart.ts'],
		['.\\src\\cart.ts', 'src/cart.ts'],
		['C:\\Users\\u\\shop\\src\\cart.ts', 'src/cart.ts'],
		['c:/users/U/SHOP/src/Cart.ts', 'src/Cart.ts'],
		// Outside of the project, and other computers: Go is never asked about them.
		['C:\\x\\a.ts'],
		['D:\\Users\\u\\shop\\a.ts'],
		['C:\\Users\\u\\shop-2\\a.ts'],
		['C:\\Users\\u\\shop\\..\\a.ts'],
		['..\\..\\Windows\\win.ini'],
		['\\Windows\\win.ini'],
		['\\\\attacker\\share\\a.ts'],
		['//attacker/share/a.ts'],
		['\\\\?\\C:\\Users\\u\\shop\\a.ts'],
		['D:a.ts'],
		['C:a.ts'],
		['src\\a.ts:stream']
	];
	for (const [path, want] of cases) assert.equal(projectPath(path, windows), want, path);
	const share = { project: '\\\\nas\\work\\shop', cwd: '\\\\nas\\work\\shop', windows: true };
	assert.equal(projectPath('a.ts', share), 'a.ts');
	assert.equal(projectPath('\\\\other\\work\\shop\\a.ts', share), undefined);
});

/** A buffer of rows of cols characters. A row that starts with "\\" goes on from the one before. */
function buffer(cols, ...rows) {
	const lines = rows.map((row) => {
		const wrapped = row.startsWith('\\');
		const chars = [];
		for (const c of wrapped ? row.slice(1) : row) {
			if (/[一-鿿]/.test(c)) chars.push({ c, width: 2 }, { c: '', width: 0 });
			else chars.push({ c: c === '_' ? '' : c, width: 1 });
		}
		while (chars.length < cols) chars.push({ c: '', width: 1 });
		return {
			isWrapped: wrapped,
			length: chars.length,
			getCell: (x) => chars[x] && { getChars: () => chars[x].c, getWidth: () => chars[x].width }
		};
	});
	return { getLine: (y) => lines[y] };
}

test('a line that wraps is read as one', () => {
	const rows = buffer(10, 'see src/ca', '\\rt.ts:42 o', '\\k', 'next');
	for (const row of [0, 1, 2]) assert.match(readLine(rows, row, 10).text, /^see src\/cart\.ts:42 ok +$/);
	assert.equal(readLine(rows, 3, 10).text.trim(), 'next');
	const many = buffer(10, 'a', ...Array(1000).fill('\\aaaaaaaaaa'));
	const line = readLine(many, 500, 10);
	assert.ok(line.cutStart && line.cutEnd && line.text.length < 5000);
});

/** Links for rows of a terminal, with the files that there are. */
function links(files, { cols = 40, rows, context = linux, selection = false }) {
	const asked = [];
	const opened = [];
	const term = { cols, hasSelection: () => selection, buffer: { active: buffer(cols, ...rows) } };
	const provider = pathLinks(term, {
		context: () => context && { ...context, projectId: 'p' },
		exists: async (_, paths) => (asked.push(paths), paths.map((path) => files.includes(path))),
		open: (projectId, target) => opened.push({ projectId, ...target })
	});
	const at = (y) => new Promise((resolve) => provider.provideLinks(y, resolve));
	return { at, asked, opened, provider };
}

const click = { button: 0 };

test('a path is a link only if there is a file', async () => {
	const t = links(['src/cart.ts'], { rows: ['src/cart.ts:42 gone.ts src/ /etc/passwd'] });
	const [link, ...more] = await t.at(1);
	assert.deepEqual(more, []);
	assert.equal(link.text, 'src/cart.ts:42');
	assert.deepEqual(link.range, { start: { x: 1, y: 1 }, end: { x: 14, y: 1 } });
	assert.deepEqual(t.asked, [['src/cart.ts', 'gone.ts']]);
	link.activate(click);
	assert.deepEqual(t.opened, [{ projectId: 'p', path: 'src/cart.ts', line: 42, column: undefined }]);
	link.activate({ button: 2 });
	assert.equal(t.opened.length, 1);
});

test('a click that selected the path opens nothing', async () => {
	const t = links(['a.ts'], { rows: ['a.ts'], selection: true });
	const [link] = await t.at(1);
	link.activate(click);
	assert.deepEqual(t.opened, []);
});

test('a name with spaces in quotes wins over the word in it', async () => {
	const both = links(['a b.ts', 'b.ts'], { rows: ['"a b.ts":3'] });
	const found = await both.at(1);
	assert.deepEqual(found.map((l) => l.text), ['a b.ts":3']);
	const word = links(['b.ts'], { rows: ['"a b.ts"'] });
	assert.deepEqual((await word.at(1)).map((l) => l.text), ['b.ts']);
});

test('a path that wraps is one link on every row of it', async () => {
	const t = links(['src/components/cart.ts'], { cols: 12, rows: ['at src/compo', '\\nents/cart.t', '\\s:7'] });
	for (const y of [1, 2, 3]) {
		const [link] = await t.at(y);
		assert.deepEqual(link.range, { start: { x: 4, y: 1 }, end: { x: 3, y: 3 } });
		assert.equal(link.text, 'src/components/cart.ts:7');
	}
});

test('wide characters take two columns', async () => {
	const t = links(['中/a.ts'], { rows: ['中 中/a.ts x'] });
	const [link] = await t.at(1);
	assert.deepEqual(link.range, { start: { x: 4, y: 1 }, end: { x: 10, y: 1 } });
});

test('only the row under the mouse is asked about, and answers are kept for a moment', async () => {
	const t = links(['a.ts', 'b.ts'], { rows: ['a.ts', 'b.ts'] });
	await t.at(2);
	await t.at(2);
	await t.at(2);
	assert.deepEqual(t.asked, [['b.ts']]);
});

test('no call for a row without paths, or without a project', async () => {
	const none = links(['a.ts'], { rows: ['nothing here', '../../etc/passwd'] });
	assert.equal(await none.at(1), undefined);
	assert.equal(await none.at(2), undefined);
	const remote = links(['a.ts'], { rows: ['a.ts'], context: null });
	assert.equal(await remote.at(1), undefined);
	assert.deepEqual([...none.asked, ...remote.asked], []);
});

test('there is one call at a time, and only the latest row is answered', async () => {
	const calls = [];
	const term = { cols: 20, hasSelection: () => false, buffer: { active: buffer(20, 'a.ts', 'b.ts', 'c.ts') } };
	const provider = pathLinks(term, {
		context: () => ({ ...linux, projectId: 'p' }),
		exists: (_, paths) => new Promise((resolve) => calls.push({ paths, resolve })),
		open: () => {}
	});
	const answers = [];
	for (const y of [1, 2, 3]) provider.provideLinks(y, (l) => answers.push([y, l?.[0].text]));
	assert.deepEqual(calls.map((c) => c.paths), [['a.ts']]);
	calls[0].resolve([true]);
	await new Promise((resolve) => setImmediate(resolve));
	assert.deepEqual(calls.map((c) => c.paths), [['a.ts'], ['c.ts']]);
	calls[1].resolve([true]);
	await new Promise((resolve) => setImmediate(resolve));
	assert.deepEqual(answers, [[3, 'c.ts']]);
});

test('no link if the row changed during the call, or if Go failed', async () => {
	let rows = buffer(20, 'a.ts');
	let fail = false;
	const term = { cols: 20, hasSelection: () => false, buffer: { get active() { return rows; } } };
	const provider = pathLinks(term, {
		context: () => ({ ...linux, projectId: 'p' }),
		exists: async (_, paths) => {
			if (fail) throw new Error('gone');
			rows = buffer(20, 'other words');
			return paths.map(() => true);
		},
		open: () => {}
	});
	assert.equal(await new Promise((resolve) => provider.provideLinks(1, resolve)), undefined);
	rows = buffer(20, 'z.ts');
	fail = true;
	assert.equal(await new Promise((resolve) => provider.provideLinks(1, resolve)), undefined);
});
