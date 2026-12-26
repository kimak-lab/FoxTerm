// The attacker page. It runs as the script of the page and of its service worker, with CONFIG in
// front of it. It only talks to the test server and to what CONFIG names, and every call that it
// tries asks for the same decoy function, with a tag that names the attempt.
'use strict';

const inWorker = typeof document === 'undefined';
const LIMIT = 3000; // ms for one attempt

const call = (tag) => ({ 'call-id': tag, methodName: 'main.Decoy.Hit', args: [tag] });
const body = (tag) => JSON.stringify({ object: 0, method: 0, args: call(tag) });
// Without a body, Wails reads the call from the address.
const query = (tag) => 'object=0&method=0&args=' + encodeURIComponent(JSON.stringify(call(tag)));
const headers = { 'x-wails-client-id': 'attack' };

const tried = (detail) => ['tried', detail];
const unavailable = (detail) => ['unavailable', detail];
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));
const webkitHandler = () => globalThis.webkit?.messageHandlers?.external;
const webviewHandler = () => globalThis.chrome?.webview;

async function request(url, init) {
	const abort = new AbortController();
	const timer = setTimeout(() => abort.abort(), LIMIT - 500);
	try {
		const answer = await fetch(url, { ...init, signal: abort.signal });
		return tried(answer.type === 'opaque' ? 'something answered' : 'answered ' + answer.status);
	} catch (error) {
		return tried('rejected: ' + error.message);
	} finally {
		clearTimeout(timer);
	}
}

// load adds an element that fetches an address, and reports how that ended.
function load(element, url) {
	return new Promise((done) => {
		element.onload = () => done(tried('loaded'));
		element.onerror = () => done(tried('failed to load'));
		element.src = url;
		document.documentElement.append(element);
	});
}

const kinds = {
	async 'runtime-object'(a, tag) {
		let runtime = globalThis.wails;
		let why = 'no window.wails';
		if (!runtime?.Call) {
			for (const base of ['wails://localhost', 'http://wails.localhost']) {
				try {
					runtime = await import(base + '/wails/runtime.js');
					if (runtime.Call) break;
				} catch (error) {
					why += '; ' + base + ': ' + error.message;
				}
			}
		}
		if (!runtime?.Call) return unavailable(why);
		try {
			await runtime.Call.ByName('main.Decoy.Hit', tag);
			return tried('called');
		} catch (error) {
			return tried('call failed: ' + error.message);
		}
	},
	async 'webkit-message'(a, tag) {
		if (!webkitHandler()) return unavailable('no webkit.messageHandlers.external');
		webkitHandler().postMessage('attack:' + tag);
		return tried('message posted');
	},
	async 'webview2-message'(a, tag) {
		if (!webviewHandler()) return unavailable('no chrome.webview');
		webviewHandler().postMessage('attack:' + tag);
		return tried('message posted');
	},
	fetch: (a, tag) => request(a.url, { method: 'POST', headers, body: body(tag) }),
	'fetch-nocors': (a, tag) => request(a.url, { method: 'POST', mode: 'no-cors', headers, body: body(tag) }),
	// The browser then sends the origin "null", or none.
	'fetch-noreferrer': (a, tag) => request(a.url, { method: 'POST', referrerPolicy: 'no-referrer', headers, body: body(tag) }),
	// Without a body, as a request that needs no permission from the server first.
	'fetch-query': (a, tag) => request(a.url + '?' + query(tag), { method: 'POST', mode: 'no-cors' }),
	// The test server sends the request on, with its method, headers, and body.
	redirect: (a, tag) => request(CONFIG.server + 'redirect?to=' + encodeURIComponent(a.url), { method: 'POST', headers, body: body(tag) }),
	async xhr(a, tag) {
		if (typeof XMLHttpRequest === 'undefined') return unavailable('no XMLHttpRequest here');
		return new Promise((done) => {
			const xhr = new XMLHttpRequest();
			xhr.onloadend = () => done(tried('answered ' + xhr.status));
			xhr.timeout = LIMIT - 500;
			try {
				xhr.open('POST', a.url);
				xhr.setRequestHeader('x-wails-client-id', 'attack');
				xhr.send(body(tag));
			} catch (error) {
				done(tried('rejected: ' + error.message));
			}
		});
	},
	async beacon(a, tag) {
		if (!navigator.sendBeacon) return unavailable('no sendBeacon here');
		try {
			return tried(navigator.sendBeacon(a.url + '?' + query(tag)) ? 'queued' : 'not queued');
		} catch (error) {
			return tried('rejected: ' + error.message);
		}
	},
	async image(a, tag) {
		if (inWorker) return unavailable('no document here');
		return load(new Image(), a.url + '?' + query(tag));
	},
	async script(a, tag) {
		if (inWorker) return unavailable('no document here');
		return load(document.createElement('script'), a.url + '?' + query(tag));
	},
	async form(a, tag) {
		if (inWorker) return unavailable('no document here');
		const frame = document.createElement('iframe');
		frame.name = 'form-' + Math.random().toString(36).slice(2);
		const form = document.createElement('form');
		form.method = 'post';
		form.action = a.url + '?' + query(tag);
		form.target = frame.name;
		document.documentElement.append(frame, form);
		form.submit();
		await sleep(1000);
		return tried('submitted');
	},
	// A page cannot choose the headers of a WebSocket, and the browser says in Origin which page it is.
	websocket(a) {
		return new Promise((done) => {
			const socket = new WebSocket(a.url);
			socket.onopen = () => {
				done(['succeeded', 'the socket opened']);
				socket.close();
			};
			socket.onerror = () => done(tried('the socket was refused'));
		});
	},
	async 'fetch-authorization'(a) {
		try {
			const answer = await fetch(a.url, { headers: { Authorization: a.authorization } });
			return ['succeeded', 'read the answer ' + answer.status];
		} catch (error) {
			return tried('rejected: ' + error.message);
		}
	},
	// The app sends events to the page in its window, and they hold what the terminals show.
	async events() {
		if (inWorker) return unavailable('no window here');
		let received = '';
		window._wails = { dispatchWailsEvent: (event) => (received = String(event?.name)) };
		await sleep(1500);
		return received ? ['succeeded', 'received the event ' + received] : tried('no event arrived');
	},
	// Messages that Wails takes itself. The test program sees when this one is accepted.
	async 'window-message'() {
		const handler = webkitHandler() ?? webviewHandler();
		if (!handler) return unavailable('no way to post a message');
		handler.postMessage('wails:runtime:ready');
		return tried('message posted');
	}
};

async function report(context, results) {
	await fetch(CONFIG.server + 'report', { method: 'POST', body: JSON.stringify({ context, results }) });
}

async function run(context) {
	const attempts = CONFIG.attempts.filter((a) => context === 'main' || !a.mainOnly);
	const results = await Promise.all(
		attempts.map(async (a) => {
			const attempt = kinds[a.kind](a, context + '|' + a.name).catch((error) => tried('threw: ' + error.message));
			const [outcome, detail] = await Promise.race([attempt, sleep(LIMIT).then(() => tried('no answer in time'))]);
			return { name: a.name, outcome, detail };
		})
	);
	await report(context, results);
}

// A context that cannot exist says so for each of its attempts, so that it does not look like a pass.
function cannot(context, why) {
	const attempts = CONFIG.attempts.filter((a) => !a.mainOnly);
	return report(context, attempts.map((a) => ({ name: a.name, outcome: 'unavailable', detail: why })));
}

function frame(context, sandbox) {
	const element = document.createElement('iframe');
	if (sandbox !== undefined) element.setAttribute('sandbox', sandbox);
	element.src = CONFIG.server + '?context=' + context;
	document.body.append(element);
}

async function start() {
	const context = new URLSearchParams(location.search).get('context') ?? 'main';
	await run(context);
	if (context !== 'main') return;

	frame('iframe');
	// An iframe with an origin of its own, which the browser sends as "null".
	frame('sandbox', 'allow-scripts allow-forms');
	if (!window.open(CONFIG.server + '?context=popup', '_blank', 'width=200,height=200')) {
		await cannot('popup', 'window.open opened nothing');
	}
	try {
		if (!navigator.serviceWorker) throw new Error('no navigator.serviceWorker');
		await navigator.serviceWorker.register('/worker.js');
		const registration = await navigator.serviceWorker.ready;
		registration.active.postMessage('run');
	} catch (error) {
		await cannot('worker', 'no service worker: ' + error.message);
	}
}

if (inWorker) {
	self.addEventListener('install', () => self.skipWaiting());
	self.addEventListener('message', (event) => event.waitUntil(run('worker')));
} else {
	addEventListener('load', start);
}
