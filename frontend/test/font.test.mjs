import assert from 'node:assert/strict';
import test from 'node:test';
import { fontToFit, smallerFont } from '../src/lib/domain/font.ts';

const area = (width, height) => ({ width, height });

test('the font grows and shrinks to fill the tile', () => {
	assert.equal(fontToFit(13, area(640, 400), area(1280, 800)), 26);
	assert.equal(fontToFit(13, area(1280, 800), area(640, 400)), 6.5);
	assert.equal(fontToFit(13, area(640, 400), area(640, 400)), 13);
});

test('the side with the least room decides', () => {
	assert.equal(fontToFit(10, area(600, 400), area(1800, 800)), 20);
	assert.equal(fontToFit(10, area(600, 400), area(900, 1600)), 15);
});

test('the font is rounded down, so that the terminal does not get larger than the tile', () => {
	assert.equal(fontToFit(10, area(100, 100), area(119, 119)), 11.5);
});

test('the font has limits', () => {
	assert.equal(fontToFit(13, area(2000, 2000), area(100, 100)), 5);
	assert.equal(fontToFit(13, area(100, 100), area(4000, 4000)), 72);
});

test('the font stays while nothing is drawn or the tile is hidden', () => {
	assert.equal(fontToFit(13, area(0, 0), area(800, 600)), 13);
	assert.equal(fontToFit(13, area(800, 600), area(-14, 0)), 13);
});

test('a smaller font is tried until the terminal fits', () => {
	assert.equal(smallerFont(13, area(801, 600), area(800, 600)), 12.5);
	assert.equal(smallerFont(13, area(800, 601), area(800, 600)), 12.5);
	assert.equal(smallerFont(13, area(800, 600), area(800, 600)), undefined);
	assert.equal(smallerFont(5, area(900, 600), area(800, 600)), undefined);
});
