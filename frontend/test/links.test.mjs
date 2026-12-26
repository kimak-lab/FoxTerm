import assert from 'node:assert/strict';
import { test } from 'node:test';
import { localURL, loopbackLink } from '../src/lib/domain/links.ts';

const port = (url) => loopbackLink(url)?.port;

test('links to the computer of the terminal', () => {
	assert.equal(port('http://localhost:5173'), 5173);
	assert.equal(port('http://localhost:5173/'), 5173);
	assert.equal(port('https://localhost:8443/app'), 8443);
	assert.equal(port('http://127.0.0.1:8000'), 8000);
	assert.equal(port('http://127.0.0.2:8000'), 8000);
	assert.equal(port('http://127.255.255.254:8000'), 8000);
	assert.equal(port('http://[::1]:3000'), 3000);
	assert.equal(port('http://[::1]'), 80);
	assert.equal(port('HTTP://LOCALHOST:5173'), 5173);
	assert.equal(port('http://app.localhost:5173'), 5173);
	// Printed by servers that listen on all addresses. A browser here would connect to itself.
	assert.equal(port('http://0.0.0.0:8000/'), 8000);
	assert.equal(port('http://[::]:8000/'), 8000);
});

test('the numbers without one in the address', () => {
	assert.equal(port('http://localhost'), 80);
	assert.equal(port('https://localhost/x'), 443);
	assert.equal(port('http://localhost:80'), 80);
	assert.equal(port('https://localhost:80'), 80);
	assert.equal(port('http://localhost:443'), 443);
	assert.equal(port('http://localhost:'), 80);
});

test('other spellings of the same computer are not missed', () => {
	for (const url of [
		'http://localhost.:5432',
		'http://127.0.0.1.:5432',
		'http://127.1:5432',
		'http://127.0.1:5432',
		'http://2130706433:5432',
		'http://0x7f.0.0.1:5432',
		'http://0177.0.0.1:5432',
		'http://0:5432',
		'http://[0:0:0:0:0:0:0:1]:5432',
		'http://[::ffff:127.0.0.1]:5432',
		'http://[0:0:0:0:0:ffff:7f00:1]:5432',
		'http://%6c%6f%63%61%6c%68%6f%73%74:5432',
		'http://ⓛocalhost:5432',
		'http://１２７.0.0.1:5432',
		'http://127。0。0。1:5432',
		'http://user:password@localhost:5432',
		'http://example.com@127.0.0.1:5432',
		'http://localhost\\@example.com:5432',
		'http://loc\talhost:5432',
		'http:localhost:5432',
		'http:///localhost:5432'
	]) {
		assert.ok(loopbackLink(url), url);
	}
});

test('other links are left alone', () => {
	for (const url of [
		'http://localhost.example.com',
		'http://localhost.example.com:5173',
		'http://127.0.0.1@example.com',
		'http://localhost@example.com',
		'http://localhost:5173@example.com',
		'http://[::1]@example.com',
		'http://example.com\\@localhost',
		'http://example.com/http://localhost:5173',
		'http://example.com/?next=http://127.0.0.1',
		'http://example.com#@localhost',
		'http://127.0.0.1.example.com',
		'http://127.0.0.1.nip.io',
		'http://mylocalhost',
		'http://localhost-5173.example.com',
		'http://localhost%2eexample.com',
		'http://128.0.0.1',
		'http://10.127.0.1',
		'http://192.168.1.10:5173',
		'http://[::2]',
		'http://[fe80::1]',
		'http://[::ffff:192.168.1.10]',
		'http://example.com',
		'https://example.com:5173/localhost',
		// Not http or https.
		'ftp://localhost',
		'file://localhost/etc/passwd',
		'javascript://localhost/%0aalert(1)',
		// Not addresses.
		'http://[::1',
		'http://localhost:65536',
		'http://localhost:abc',
		'http://localhost:0',
		'localhost:5173',
		''
	]) {
		assert.equal(loopbackLink(url), undefined, url);
	}
});

test('the address that is shown is the one that a browser reads', () => {
	assert.equal(loopbackLink('http://2130706433:5432').address, 'http://127.0.0.1:5432/');
	assert.equal(loopbackLink('http://localhost:5173/a b\u202e').address, 'http://localhost:5173/a%20b%E2%80%AE');
});

test('the path, the query, and the fragment are kept with another number', () => {
	const url = (link, local) => localURL(loopbackLink(link), local);
	assert.equal(url('http://localhost:5173', 5174), 'http://localhost:5174/');
	assert.equal(url('http://127.0.0.1:8888/lab?token=a%20b&x=1#top', 8889), 'http://localhost:8889/lab?token=a%20b&x=1#top');
	assert.equal(url('http://[::1]:3000/a', 3000), 'http://localhost:3000/a');
	assert.equal(url('http://0.0.0.0:8000/', 8000), 'http://localhost:8000/');
	// The default number of the address must not stay behind.
	assert.equal(url('http://localhost/x', 1080), 'http://localhost:1080/x');
	assert.equal(url('https://localhost/x', 1443), 'https://localhost:1443/x');
	// A number that is the default of the other scheme is kept.
	assert.equal(url('https://localhost:8443/', 80), 'https://localhost:80/');
	assert.equal(url('http://tenant.localhost:5173/x', 5174), 'http://tenant.localhost:5174/x');
	// Nothing from the address can change where it goes.
	assert.equal(url('http://localhost:5173//example.com/', 5173), 'http://localhost:5173//example.com/');
	assert.equal(url('http://user:password@localhost:5173/', 5173), 'http://localhost:5173/');
});
