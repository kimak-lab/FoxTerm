import assert from 'node:assert/strict';
import { test } from 'node:test';
import { findFiles, prepare } from '../src/lib/domain/find.ts';
import { work } from './work.mjs';

const paths = [
	'README.md',
	'cart.md',
	'src/cart.ts',
	'src/cartTotals.ts',
	'src/components/cart/index.ts',
	'src/lib/checkout-address.ts',
	'test/cart.test.ts',
	'docs/car rental transactions.txt',
	'src/CartList.svelte',
	'Emoji/😀.txt',
	'İstanbul/Map.ts'
];
const candidates = prepare(paths);
const find = (query, max = 50) => findFiles(candidates, query, max).paths;

test('letters that are apart find a file', () => {
	assert.equal(find('cartts')[0], 'src/cart.ts');
	assert.ok(find('cartts').includes('src/cartTotals.ts'));
	assert.ok(!find('cartts').includes('README.md'));
});

test('the name counts for more than the folders, and a whole match for more than a part', () => {
	assert.equal(find('cart.ts')[0], 'src/cart.ts');
	assert.deepEqual(find('cart').slice(0, 2), ['cart.md', 'src/cart.ts']);
	assert.ok(find('cart').indexOf('test/cart.test.ts') < find('cart').indexOf('src/components/cart/index.ts'));
	assert.equal(find('index')[0], 'src/components/cart/index.ts');
});

test('the first letters of the words of a name find it', () => {
	assert.equal(find('cl')[0], 'src/CartList.svelte');
	assert.equal(find('coa')[0], 'src/lib/checkout-address.ts');
});

test('letter case and the direction of slashes do not count', () => {
	for (const query of ['SRC/CART.TS', 'src\\cart.ts', './src/cart.ts', 'Src\\Cart.ts']) {
		assert.equal(find(query)[0], 'src/cart.ts', query);
	}
	assert.equal(find('components\\cart\\index')[0], 'src/components/cart/index.ts');
});

test('each word has to match', () => {
	assert.equal(find('cart test')[0], 'test/cart.test.ts');
	assert.equal(find('index components')[0], 'src/components/cart/index.ts');
	assert.deepEqual(find('cart zz'), []);
});

test('without a query, the first files are shown, and the number of all matches is told', () => {
	assert.deepEqual(findFiles(candidates, '  ', 2), { paths: ['README.md', 'cart.md'], total: paths.length });
	const found = findFiles(candidates, 'cart', 2);
	assert.equal(found.paths.length, 2);
	assert.ok(found.total > 2);
	assert.deepEqual(findFiles(candidates, 'nothing like this', 2), { paths: [], total: 0 });
});

test('other scripts and characters', () => {
	assert.equal(find('😀')[0], 'Emoji/😀.txt');
	// Lower case is longer than the name here.
	assert.equal(find('map')[0], 'İstanbul/Map.ts');
});

test('a large project is searched quickly', () => {
	const many = Array.from({ length: 100_000 }, (_, i) => `src/package-${i % 250}/module${i % 4}/someComponent${i}.svelte`);
	many.push('src/cart.ts');
	const large = prepare(many);
	const worked = work();
	for (const query of ['c', 'comp', 'cartts', 'some 99', 'zzzz']) findFiles(large, query, 50);
	const took = worked();
	// Five searches, with much room for a slow computer.
	assert.ok(took < 5000, `${took} ms`);
	assert.equal(findFiles(large, 'cartts', 50).paths[0], 'src/cart.ts');
});
