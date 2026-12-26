import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import test from 'node:test';

const src = new URL('../src/', import.meta.url);

/** What the files of each layer may import from this app. CONTRIBUTING.md describes them. */
const layers = {
	domain: ['domain'],
	infra: ['domain', 'infra'],
	state: ['domain', 'infra', 'state'],
	components: ['domain', 'infra', 'state', 'components', 'hooks', 'utils'],
	hooks: ['hooks', 'utils'],
	utils: [],
	routes: ['domain', 'infra', 'state', 'components', 'hooks', 'utils', 'routes']
};

/** The only files that know the generated bindings, and whether they may use more than types of them. */
const bindings = { 'lib/infra/backend.ts': true, 'lib/domain/types.ts': false };

const layerOf = (path) => (path.startsWith('routes/') ? 'routes' : path.replace(/^lib\//, '').split(/[/.]/)[0]);

/** Every module that a source names, with whether it only takes types. */
function imports(source) {
	const code = source.replace(/<!--[\s\S]*?-->/g, '');
	const found = [];
	for (const m of code.matchAll(/^[ \t]*(?:import|export)\s+(type\s+)?(?:[^;'"]*?\s+from\s+)?['"]([^'"]+)['"]/gm)) found.push({ from: m[2], type: !!m[1] });
	for (const m of code.matchAll(/\bimport\(\s*['"]([^'"]+)['"]/g)) found.push({ from: m[1], type: false });
	return found;
}

/** What a file imports although its layer does not allow it. */
function problems(path, source) {
	const layer = layerOf(path);
	const allowed = layers[layer];
	if (!allowed) return [`${path} is in no layer`];
	const out = [];
	for (const { from, type } of imports(source)) {
		let ok = true;
		if (from.includes('/bindings/')) ok = path in bindings && (type || bindings[path]);
		else if (from.startsWith('@wailsio/')) ok = layer === 'infra';
		else {
			// The generated components use relative paths among themselves.
			const target = from.startsWith('#lib/') ? `lib/${from.slice(5)}` : from.startsWith('.') ? new URL(from, `file:///${path}`).pathname.slice(1) : '';
			if (target.startsWith('lib/') || target.startsWith('routes/')) ok = target === 'routes/$types' || allowed.includes(layerOf(target));
			// The domain runs in the tests without a page, and only names the types of packages.
			else if (layer === 'domain') ok = type;
		}
		if (!ok) out.push(`${path} may not import ${from}`);
	}
	return out;
}

test('the imports of the page only go from the outside to the domain', () => {
	const names = readdirSync(src, { recursive: true })
		.map((name) => name.replaceAll('\\', '/'))
		.filter((name) => /\.(ts|js|svelte)$/.test(name) && (name.startsWith('lib/') || name.startsWith('routes/')));
	for (const layer of Object.keys(layers)) assert.ok(names.some((name) => layerOf(name) === layer), `there is nothing in ${layer}`);
	for (const name of Object.keys(bindings)) assert.ok(names.includes(name), `${name} is gone`);
	assert.deepEqual(names.flatMap((name) => problems(name, readFileSync(new URL(name, src), 'utf8'))), []);
});

test('the check of the layers notices what it is for', () => {
	for (const [path, source, ok] of [
		['lib/domain/a.ts', "import { b } from '#lib/domain/b.ts';", true],
		['lib/domain/a.ts', "import type { Text } from '@codemirror/state';", true],
		['lib/domain/a.ts', "import { Text } from '@codemirror/state';", false],
		['lib/domain/a.ts', "import { b } from '#lib/infra/backend.ts';", false],
		['lib/domain/a.ts', "import type { B } from '#lib/components/common/confirm.svelte';", false],
		['lib/domain/a.ts', "import type { B } from '../../../bindings/foxterm/internal/domain/session';", false],
		['lib/domain/types.ts', "export type { B } from '../../../bindings/foxterm/internal/domain/session';", true],
		['lib/domain/types.ts', "export { B } from '../../../bindings/foxterm/internal/domain/session';", false],
		['lib/infra/a.ts', "import {\n\tEvents\n} from '@wailsio/runtime';", true],
		['lib/infra/a.ts', "import { projects } from '#lib/state/projects.svelte.ts';", false],
		['lib/infra/a.ts', "const a = import('../state/projects.svelte.ts');", false],
		['lib/state/a.ts', "import { Events } from '@wailsio/runtime';", false],
		['lib/state/a.ts', "import Confirm from '#lib/components/common/confirm.svelte';", false],
		['lib/components/common/a.svelte', "\timport { SessionService } from '#lib/infra/backend.ts';", true],
		['lib/components/common/a.svelte', "\timport { SessionService } from '../../../../bindings/foxterm/internal/adapter/ui';", false],
		['lib/components/common/a.svelte', "\timport Page from '../../../routes/+page.svelte';", false],
		['lib/elsewhere/a.ts', '', false]
	]) {
		assert.equal(problems(path, source).length === 0, ok, `${path}: ${source}`);
	}
});
