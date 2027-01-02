import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import test from 'node:test';
import { parse } from 'svelte/compiler';
import { catalogs, id } from '../src/lib/domain/i18n/id/index.ts';
import { t, tm, tn, useLocale } from '../src/lib/domain/i18n/index.ts';
import { translate, VERB } from '../src/lib/domain/i18n/messages.ts';
import messages from '../src/lib/domain/i18n/messages.id.json' with { type: 'json' };

const src = new URL('../src/', import.meta.url);
const sources = readdirSync(src, { recursive: true })
	.map((name) => name.replaceAll('\\', '/'))
	// The catalogs have the texts themselves.
	.filter((name) => /\.(ts|svelte)$/.test(name) && !name.startsWith('lib/domain/i18n/') && !name.endsWith('.d.ts'))
	.map((name) => ({ name, text: readFileSync(new URL(name, src), 'utf8') }));

/** Names that are the same in every language, and texts that are not for people. */
const same = new Set([
	'FoxTerm', 'Claude', 'Claude Code', 'Codex', 'MCP', 'Git', 'GitHub', 'SSH', 'SSO', 'URL', 'VPN', 'QR', 'AI',
	'English', 'Bahasa Indonesia', 'JSON', 'OK', 'Ctrl', 'Shift', 'Alt', 'Enter', 'Esc', 'Tab', 'Cmd', 'IDE',
	'Google Chrome', 'Chrome', 'Chromium', 'Brave', 'Microsoft Edge', 'Edge', 'VS Code', 'Cursor', 'Zed', 'Antigravity',
	'Windsurf', 'Node.js',
	// Names of keys, and examples of what to type, which are the same in every language.
	'Print Screen', 'Alt+↑', 'Alt+↓', 'Ctrl+S', 'Ctrl+Enter', 'Acme', 'Backend', 'foxterm/', 'example.com', 'foxterm.example.com', 'localhost:5173', 'npm test',
	'http://localhost:5173', 'https://foxterm.example.com/invite#…',
	// The preview of the terminal font.
	'~/project $ git status\n0O 1lI {} [] => != "quoted"', 'Linux', 'macOS', 'Windows', 'Ubuntu', 'Wayland', 'GNOME', 'KDE', 'LSP', 'HTTP', 'HTTPS', 'UDP', 'TCP'
]);

/** Attributes whose text the user reads. */
const read = new Set([
	'title', 'aria-label', 'aria-description', 'aria-roledescription', 'aria-valuetext', 'placeholder', 'label', 'description', 'alt',
	'searchLabel', 'defaultLabel', 'heading', 'text', 'message', 'action', 'empty', 'hint'
]);

const words = (text) => /\p{L}{2,}/u.test(text) && !same.has(text.trim());
/** Whether a string anywhere in the code reads as a sentence or a phrase, not as a class name, a key, or a path. */
const prose = (text) => {
	const plain = text.trim();
	if (same.has(plain) || !/\p{L}{2}[^\s]*\s+[^\s]*\p{L}/u.test(plain)) return false;
	return /^\p{Lu}\p{Ll}*[’']?\p{Ll}*[,:]?\s/u.test(plain) || /\p{Ll}{2}[.?!…]$/u.test(plain);
};

const calls = new Set(['t', 'tn', 'tm']);
/** Calls whose strings are for the program. */
const code = new Set(['cn', 'on', 'includes', 'startsWith', 'endsWith', 'split', 'join', 'replace', 'querySelector', 'closest', 'matchMedia', 'log', 'warn', 'error', 'debug']);

/** Walks an expression or a script, and reports every string that the user would read. */
function strings(node, visible, report) {
	if (!node || typeof node.type !== 'string') return;
	switch (node.type) {
		case 'Literal':
			if (typeof node.value === 'string' && (visible ? words(node.value) : prose(node.value))) report(node, node.value);
			return;
		case 'TemplateLiteral': {
			const whole = node.quasis.map((q) => q.value.cooked ?? '').join('x ');
			const text = node.quasis.map((q) => q.value.cooked ?? '').join(' ');
			if (visible ? node.quasis.some((q) => words(q.value.cooked ?? '')) : prose(whole) && words(text)) report(node, text);
			for (const e of node.expressions) strings(e, visible, report);
			return;
		}
		case 'CallExpression': {
			const name = node.callee.type === 'Identifier' ? node.callee.name : node.callee.property?.name;
			// The arguments of a translation are not translated again, and what it is called on can hold text.
			if (calls.has(name) || code.has(name)) {
				strings(node.callee.object, visible, report);
				return;
			}
			break;
		}
		case 'BinaryExpression':
			// What something is compared with is not shown.
			if (['===', '!==', '==', '!='].includes(node.operator)) return;
			break;
		case 'ImportDeclaration':
		case 'ExportAllDeclaration':
		case 'TSTypeAnnotation':
		case 'TSTypeAliasDeclaration':
		case 'TSInterfaceDeclaration':
		case 'TSTypeParameterInstantiation':
			return;
		case 'MemberExpression':
			strings(node.object, visible, report);
			return;
		case 'ConditionalExpression':
			strings(node.test, false, report);
			strings(node.consequent, visible, report);
			strings(node.alternate, visible, report);
			return;
		case 'Property':
			// A label in a constant is a key that is translated where it is shown.
			if (node.value.type === 'Literal' && node.value.value in id) return;
			strings(node.value, visible, report);
			return;
	}
	for (const value of Object.values(node)) {
		if (Array.isArray(value)) for (const child of value) strings(child, visible, report);
		else strings(value, visible, report);
	}
}

/** Walks the markup of a component. */
function markup(node, report) {
	if (!node || typeof node.type !== 'string') return;
	if (node.type === 'Text') {
		if (words(node.data)) report(node, node.data.trim());
		return;
	}
	if (node.type === 'ExpressionTag' || node.type === 'HtmlTag') return strings(node.expression, true, report);
	if (node.type === 'Comment' || node.type === 'StyleSheet') return;
	for (const attribute of node.attributes ?? []) {
		if (attribute.type !== 'Attribute') {
			strings(attribute.expression, false, report);
			continue;
		}
		const visible = read.has(attribute.name);
		for (const part of [attribute.value].flat()) {
			if (part?.type === 'Text') {
				if (visible && words(part.data)) report(part, part.data);
			} else if (part?.type === 'ExpressionTag') strings(part.expression, visible, report);
		}
	}
	for (const [key, value] of Object.entries(node)) {
		if (key === 'attributes') continue;
		for (const child of [value].flat()) {
			if (child?.type === 'Fragment') for (const n of child.nodes) markup(n, report);
			else if (child?.type?.endsWith('Block') || child?.type === 'Fragment') markup(child, report);
			else if (child?.type && /^(test|expression|context|key)$/.test(key)) strings(child, false, report);
		}
	}
}

/** The texts of a file that are written out instead of translated. */
function untranslated({ name, text }) {
	const source = name.endsWith('.svelte') ? text : `<script lang="ts">${text}</script>`;
	const tree = parse(source, { modern: true });
	const found = [];
	const report = (node, value) => found.push(`${name}:${source.slice(0, node.start).split('\n').length}: ${value.trim()}`);
	strings(tree.instance?.content, false, report);
	strings(tree.module?.content, false, report);
	for (const node of tree.fragment.nodes) markup(node, report);
	return found;
}

test('every text of the page is translated', () => {
	assert.deepEqual(sources.flatMap(untranslated), []);
});

test('the check for texts notices what it is for', () => {
	for (const [source, ok] of [
		['<p>Hello there</p>', false],
		["<p>{t('General')}</p>", true],
		['<p>{n} files</p>', false],
		["<p>{open ? 'Yes' : 'No'}</p>", false],
		['<button title="Close">×</button>', false],
		["<button aria-label={`Remove ${name}`}></button>", false],
		['<p class="text-muted-foreground text-sm">FoxTerm</p>', true],
		["<p class={cn('flex gap-2', big && 'text-lg')}></p>", true],
		["<script>let error = 'This did not work.';</script>", false],
		["<script>if (e.key === 'Enter') go();</script>", true],
		["<script>const list = [{ label: 'General' }];</script>", true],
		['{#if a}<p>Not yet</p>{/if}', false],
		['{#each list as x (x)}<p>Item</p>{:else}<p>{x}</p>{/each}', false],
		['{#snippet a()}<p>Inside</p>{/snippet}', false]
	]) {
		assert.equal(untranslated({ name: 'a.svelte', text: source }).length === 0, ok, source);
	}
});

const places = (text) => [...text.matchAll(/\{\w+\}/g)].map((m) => m[0]).sort();

test('a translation takes the same arguments, and no two differ for one text', () => {
	const seen = new Map();
	for (const [file, catalog] of Object.entries(catalogs)) {
		for (const [english, translated] of Object.entries(catalog)) {
			// Indonesian has one form for any number, so the one of a single thing can leave the number out.
			const missing = places(translated).filter((p) => !places(english).includes(p) && p !== '{count}');
			const lost = places(english).filter((p) => !places(translated).includes(p) && p !== '{count}');
			assert.deepEqual([missing, lost], [[], []], `${file}: ${english}`);
			if (seen.has(english)) assert.equal(translated, seen.get(english), `${file} has another translation of "${english}"`);
			seen.set(english, translated);
		}
	}
});

test('every translation is used', () => {
	const all = sources.map((s) => s.text).join('\n');
	const used = (key) => [`'${key.replaceAll("'", "\\'")}'`, `"${key}"`, `\`${key}\``].some((quoted) => all.includes(quoted));
	assert.deepEqual(Object.keys(id).filter((key) => !used(key)), []);
});

test('t and tn show the language of the page', () => {
	assert.equal(t('Version {version}', { version: '1.2' }), 'Version 1.2');
	useLocale(() => 'id');
	try {
		assert.equal(t('Version {version}', { version: '1.2' }), 'Versi 1.2');
		assert.equal(tn(2, 'Version {version}', 'Version {version} is available.', { version: 3 }), 'Versi 3 tersedia.');
		assert.equal(tm('not in any catalog'), 'not in any catalog');
	} finally {
		useLocale(() => 'en');
	}
});

test('a message of Go is translated with its arguments', () => {
	const catalog = {
		'It is over.': 'Sudah berakhir.',
		'Cannot open %s: %w': 'Tidak dapat membuka %s: %w',
		'%d of %d are left.': 'Tersisa %d dari %d.',
		'%s is not on %s.': 'Di %[2]s tidak ada %[1]s.',
		'Unknown editor: %q': 'Editor tidak dikenal: %q',
		'100%% sure': '100%% yakin'
	};
	for (const [message, want] of [
		['It is over.', 'Sudah berakhir.'],
		['Cannot open /a: b: It is over.', 'Tidak dapat membuka /a: b: Sudah berakhir.'],
		['Cannot open /tmp/x: permission denied', 'Tidak dapat membuka /tmp/x: permission denied'],
		['3 of 5 are left.', 'Tersisa 3 dari 5.'],
		['codex is not on laptop.', 'Di laptop tidak ada codex.'],
		['Unknown editor: "a\\"b"', 'Editor tidak dikenal: "a\\"b"'],
		['100% sure', '100% yakin'],
		['shop/api: It is over.', 'shop/api: Sudah berakhir.'],
		['It is over.\nSomething else', 'Sudah berakhir.\nSomething else'],
		['Nothing is known of this', 'Nothing is known of this']
	]) {
		assert.equal(translate(message, catalog), want, message);
	}
});

// Each format is filled in with arguments that look like real ones, and has to be found again.
test('every message of the catalog is translated back from its own format', () => {
	const arg = { s: 'alpha', d: '7', v: 'beta', w: 'gamma', q: '"delta"', T: 'epsilon' };
	const fill = (format, args) => {
		let next = 0;
		return format.replace(VERB, (_, number, verb) => (verb === '%' ? '%' : args[number ? number - 1 : next++]));
	};
	for (const [format, translated] of Object.entries(messages)) {
		const verbs = [...format.matchAll(VERB)].map((m) => m[2]).filter((v) => v !== '%');
		const args = verbs.map((v, i) => (v === 'd' ? `${i}` : v === 'q' ? `"a${i}"` : `${arg[v]}${i}`));
		const taken = [...translated.matchAll(VERB)].map((m) => m[2]).filter((v) => v !== '%');
		assert.equal(taken.length, verbs.length, `${format}: the translation takes other arguments`);
		assert.equal(translate(fill(format, args), messages), fill(translated, args), format);
	}
});
