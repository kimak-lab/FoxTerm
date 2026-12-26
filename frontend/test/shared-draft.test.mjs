// The link to the shared draft against a stand-in for the host that orders changes as the Go one does, over
// connections that are slow and break. The clock is simulated.
import assert from 'node:assert/strict';
import { beforeEach, afterEach, mock, test } from 'node:test';
import { history, undo } from '@codemirror/commands';
import { ChangeSet, EditorState, Text } from '@codemirror/state';
import { DraftLink, MAX_DRAFT, peers, setPeers } from '../src/lib/infra/shared-draft.ts';

beforeEach(() => mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 1_000_000 }));
afterEach(() => mock.timers.reset());

/** Lets the simulated time pass, with everything that waits for a promise in between. */
async function pass(ms, step = 10) {
	for (let at = 0; at < ms; at += step) {
		mock.timers.tick(step);
		await new Promise((r) => setImmediate(r));
	}
}

function random(seed) {
	return () => {
		seed = (seed + 0x6d2b79f5) | 0;
		let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
		t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

const failure = (code, message = code) => Object.assign(new Error(message), { cause: { code } });

/** The authority. keep is how many updates it keeps, and refuse makes pushes fail. */
class Authority {
	id = 'draft-1';
	doc = Text.empty;
	log = [];
	first = 0;
	seats = new Map(); // client -> {owner, own, cursor}
	subs = new Map(); // connection -> {client, version}
	clients = 0;
	keep = 2000;
	refuse;
	get version() {
		return this.first + this.log.length;
	}
	cursors(except) {
		return [...this.subs]
			.filter(([conn, sub]) => conn !== except && this.seats.get(sub.client).cursor)
			.map(([conn, sub]) => ({ client: sub.client, who: conn.name, person: { id: 'owner' }, ...this.seats.get(sub.client).cursor }));
	}
	since(version) {
		if (version < this.first || version > this.version) return;
		return this.log.slice(version - this.first).map((u) => ({ client: u.client, changes: u.changes.toJSON() }));
	}
	open(conn, a) {
		let client = a.client;
		if (this.seats.get(client)?.owner !== conn.name) {
			client = 'c' + ++this.clients;
			this.seats.set(client, { owner: conn.name, own: 0 });
		}
		this.subs.set(conn, { client, version: this.version });
		const out = { terminal: a.terminal, draft: this.id, client, version: this.version, from: this.version, updates: [], cursors: this.cursors(conn) };
		const updates = a.draft === this.id && client === a.client ? this.since(a.version) : undefined;
		if (updates) Object.assign(out, { from: a.version, updates });
		else out.text = this.doc.toString();
		return out;
	}
	push(conn, a) {
		const refused = this.refuse?.(conn, a);
		if (refused) throw refused;
		const seat = this.seats.get(a.client);
		const sub = this.subs.get(conn);
		if (a.draft !== this.id || !seat || sub?.client !== a.client || a.version < this.first || a.version < seat.own) throw failure('behind');
		assert.ok(a.version <= this.version, 'a version that does not exist yet');
		let length = a.version === this.version ? this.doc.length : this.log[a.version - this.first].changes.length;
		let sets = a.changes.map((json) => {
			const set = ChangeSet.fromJSON(JSON.parse(JSON.stringify(json)));
			assert.equal(set.length, length, 'a change that does not fit');
			length = set.newLength;
			return set;
		});
		let cursor = a.cursor && { ...a.cursor };
		for (const accepted of this.log.slice(a.version - this.first)) {
			let other = accepted.changes.desc;
			sets = sets.map((set) => {
				const mapped = set.map(other);
				other = other.mapDesc(set, true);
				return mapped;
			});
			if (cursor) cursor = { anchor: other.mapPos(cursor.anchor), head: other.mapPos(cursor.head) };
		}
		for (const changes of sets) this.#append({ client: a.client, changes });
		if (sets.length) seat.own = this.version;
		if (cursor) seat.cursor = cursor;
		this.tell();
	}
	#append(update) {
		this.doc = update.changes.apply(this.doc);
		assert.ok(this.doc.toString().isWellFormed(), 'half a character in the draft');
		for (const seat of this.seats.values()) {
			if (seat.cursor) seat.cursor = { anchor: update.changes.mapPos(seat.cursor.anchor), head: update.changes.mapPos(seat.cursor.head) };
		}
		this.log.push(update);
		while (this.log.length > this.keep) {
			this.log.shift();
			this.first++;
		}
	}
	tell() {
		for (const [conn, sub] of this.subs) {
			const out = { terminal: 't1', draft: this.id, version: this.version, from: sub.version, updates: this.since(sub.version), cursors: this.cursors(conn) };
			if (!out.updates) Object.assign(out, { from: this.version, updates: [], text: this.doc.toString() });
			sub.version = this.version;
			conn.down(() => conn.link.receive(structuredClone(out)));
		}
	}
	leave(conn) {
		this.subs.delete(conn);
		this.tell();
	}
}

/** One editor, with its connection. Each direction is in order, and what is on its way is lost when it breaks. */
function editor(authority, name, { latency = 0, rand = () => 0.5, ...options } = {}) {
	const view = {
		state: EditorState.create(),
		setState(state) {
			this.state = state;
		},
		dispatch(trs) {
			for (const tr of trs) {
				assert.equal(tr.startState, this.state);
				this.state = tr.state;
			}
		}
	};
	let up = true;
	let link = 0;
	const last = {};
	const waiting = new Set();
	const conn = {
		name,
		send(way, fn) {
			if (!up) return;
			const now = Date.now();
			const at = Math.max(last[way] ?? 0, now + latency * (0.5 + rand()));
			last[way] = at;
			const mine = link;
			setTimeout(() => mine === link && fn(), Math.max(1, at - now));
		},
		down: (fn) => conn.send('down', fn)
	};
	const call = (run) =>
		new Promise((resolve, reject) => {
			if (!up) return reject(failure(undefined, 'not connected'));
			waiting.add(reject);
			conn.send('up', () => {
				let result, error;
				try {
					result = structuredClone(run());
				} catch (e) {
					error = e;
				}
				conn.down(() => {
					waiting.delete(reject);
					if (error) reject(error);
					else resolve(result);
				});
			});
		});
	const statuses = [];
	const it = {
		conn,
		view,
		statuses,
		pushes: 0,
		get status() {
			return statuses.at(-1);
		},
		get text() {
			return view.state.doc.toString();
		},
		type(insert, from = view.state.doc.length, to = from) {
			assert.ok(!it.link.readOnly, `${name} cannot write`);
			view.dispatch([view.state.update({ changes: { from, to, insert }, selection: { anchor: from + insert.length }, userEvent: 'input.type' })]);
			it.link.edited();
		},
		drop() {
			up = false;
			link++;
			authority.leave(conn);
			for (const reject of waiting) reject(failure(undefined, 'the connection was lost'));
			waiting.clear();
			it.link.disconnected();
		},
		connect() {
			up = true;
			last.up = last.down = 0;
			it.link.connected();
		}
	};
	it.link = conn.link = new DraftLink({
		terminal: 't1',
		view,
		extensions: history(),
		host: {
			open: (a) => call(() => authority.open(conn, a)),
			push: (a) => {
				it.pushes++;
				return call(() => authority.push(conn, a));
			},
			close: () => call(() => authority.leave(conn))
		},
		status: (s) => statuses.push(s),
		...options
	});
	return it;
}

async function open(authority, names, options) {
	const list = names.map((name) => editor(authority, name, options));
	for (const e of list) e.link.resume();
	await pass(1000);
	return list;
}

const same = (authority, list) => {
	for (const e of list) assert.equal(e.text, authority.doc.toString(), `${e.conn.name} has another text`);
};

test('two people who type in the same sentence lose no letter', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 200 });
	a.type('Fix the  in the cart');
	await pass(1000);
	const first = 'total';
	const second = 'PRICE';
	for (let i = 0; i < first.length; i++) {
		// Two places of the same sentence, each going on after what they wrote last.
		a.type(first[i], i ? a.view.state.selection.main.head : 8);
		b.type(second[i], i ? b.view.state.selection.main.head : b.text.indexOf('cart'));
		await pass(70);
	}
	await pass(3000);
	same(authority, [a, b]);
	assert.equal(a.text, 'Fix the total in the PRICEcart');
	assert.equal(a.status.synced, true);
});

test('five editors with 200 ms and broken connections end with the same text and every letter', async () => {
	for (let seed = 1; seed <= 20; seed++) {
		const rand = random(seed);
		const authority = new Authority();
		const list = await open(authority, ['a', 'b', 'c', 'd', 'e'], { latency: 200, rand });
		const typed = [];
		const down = new Set();
		for (let step = 0; step < 300; step++) {
			const e = list[Math.floor(rand() * list.length)];
			if (rand() < 0.02) {
				if (down.delete(e)) e.connect();
				else {
					e.drop();
					down.add(e);
				}
			} else if (!e.link.readOnly) {
				// A letter that nothing else in the draft has, sometimes one of two halves.
				const letter = String.fromCodePoint((rand() < 0.2 ? 0x1f300 : 0x4e00) + typed.length);
				const doc = e.text;
				let at = Math.floor(rand() * (doc.length + 1));
				if (at && /[\uD800-\uDBFF]/.test(doc[at - 1])) at--;
				e.type(letter, at);
				typed.push(letter);
			}
			await pass(20);
		}
		for (const e of down) e.connect();
		await pass(40_000, 50);
		same(authority, list);
		assert.deepEqual([...authority.doc.toString()].sort(), [...typed].sort(), `seed ${seed}`);
		for (const e of list) assert.equal(e.status.aside, '', `seed ${seed}`);
		for (const e of list) e.link.destroy();
		await pass(1000);
		assert.equal(authority.subs.size, 0);
	}
});

test('a connection that breaks locks the editor, and what was not sent is sent afterwards', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	a.type('kept');
	a.drop();
	assert.equal(a.link.readOnly, true);
	assert.equal(a.status.connection, 'offline');
	assert.equal(a.status.synced, false);
	assert.deepEqual(a.view.state.field(peers), []);
	b.type('other ');
	await pass(1000);
	a.connect();
	await pass(2000);
	same(authority, [a, b]);
	assert.ok(a.text.includes('kept') && a.text.includes('other '));
	assert.equal(a.status.connection, 'online');
});

test('undo only takes back what the user wrote', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 50 });
	a.type('mine ');
	await pass(1000);
	b.type('theirs ');
	await pass(1000);
	a.type('more');
	await pass(1000);
	while (undo({ state: a.view.state, dispatch: (tr) => a.view.dispatch([tr]) })) a.link.edited();
	await pass(1000);
	same(authority, [a, b]);
	assert.equal(a.text, 'theirs ');
});

test('text that did not arrive before the whole draft replaced it is set aside', async () => {
	const authority = new Authority();
	authority.keep = 3;
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	a.type('only here');
	a.drop();
	for (let i = 0; i < 8; i++) {
		b.type('b');
		await pass(500);
	}
	a.connect();
	await pass(2000);
	assert.equal(a.text, 'bbbbbbbb');
	assert.equal(a.status.aside, 'only here');
	a.link.dismissAside();
	assert.equal(a.status.aside, '');
});

test('behind opens the draft again, while it can still be written in', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	let once = true;
	authority.refuse = (conn) => {
		if (!once || conn.name !== 'a') return;
		once = false;
		return failure('behind');
	};
	a.type('one ');
	await pass(150);
	a.type('two');
	assert.equal(a.link.readOnly, false);
	await pass(3000);
	same(authority, [a, b]);
	assert.equal(a.text, 'one two');
	assert.ok(a.statuses.every((s) => s.aside === ''));
});

test('who may not write can read, and what was typed before that was known is set aside', async () => {
	const authority = new Authority();
	const [owner] = await open(authority, ['owner']);
	owner.type('for all');
	await pass(1000);
	authority.refuse = (conn) => (conn.name === 'viewer' ? failure('no-right') : undefined);
	const [viewer] = await open(authority, ['viewer']);
	assert.equal(viewer.status.denied, true);
	assert.equal(viewer.link.readOnly, true);
	assert.equal(viewer.text, 'for all');
	assert.equal(viewer.status.aside, '');
	owner.type(' of us');
	await pass(1000);
	assert.equal(viewer.text, 'for all of us');
	const pushes = viewer.pushes;
	await pass(20_000, 100);
	assert.equal(viewer.pushes, pushes, 'it keeps trying to write');
});

test('a change that the authority keeps refusing is set aside, not tried for ever', async () => {
	const authority = new Authority();
	const [a] = await open(authority, ['a']);
	authority.refuse = (_, args) => (args.changes.length ? failure('failed', 'The change to the draft is not valid.') : undefined);
	a.type('poison');
	await pass(60_000, 100);
	assert.equal(a.status.aside, 'poison');
	assert.equal(a.text, '');
	assert.equal(a.status.connection, 'online');
	assert.ok(a.pushes < 15, `${a.pushes} pushes`);
});

test('what others write waits while an input method is at work', async () => {
	const authority = new Authority();
	let composing = false;
	const a = editor(authority, 'a', { latency: 50, composing: () => composing });
	const b = editor(authority, 'b', { latency: 50 });
	a.link.resume();
	b.link.resume();
	await pass(1000);
	composing = true;
	a.type('にほ');
	b.type('x', 0);
	await pass(1000);
	assert.equal(a.text, 'にほ', 'the text under the input method has changed');
	composing = false;
	a.link.composed();
	await pass(1000);
	same(authority, [a, b]);
	assert.ok(a.text.includes('にほ') && a.text.includes('x'));
});

test('events that come before the answer to opening are kept', async () => {
	const authority = new Authority();
	const [b] = await open(authority, ['b']);
	const a = editor(authority, 'a', { latency: 100 });
	a.link.resume();
	await pass(10);
	// As in the window of the host, where events are not in one line with answers.
	a.link.receive({ terminal: 't1', draft: authority.id, version: 1, from: 0, updates: [{ client: 'c1', changes: [[0, 'early']] }], cursors: [] });
	authority.open({ name: 'nobody', down() {} }, { terminal: 't1' });
	await pass(1000);
	assert.equal(a.text, 'early');
	b.link.destroy();
});

test('suspending takes the cursor away, and resuming goes on with the same editor', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	a.type('before');
	await pass(1000);
	assert.equal(b.view.state.field(peers).length, 1);
	const client = authority.subs.get(a.conn).client;
	a.type(' hidden');
	a.link.suspend();
	await pass(1000);
	assert.equal(authority.doc.toString(), 'before hidden', 'what was typed last is sent first');
	assert.equal(authority.subs.has(a.conn), false);
	assert.equal(b.view.state.field(peers).length, 0);
	b.type('!');
	a.link.resume();
	await pass(1000);
	same(authority, [a, b]);
	assert.equal(authority.subs.get(a.conn).client, client);
	assert.equal(a.text, 'before hidden!');
});

test('the draft cannot be made longer than the most that it can have', async () => {
	const authority = new Authority();
	let full = 0;
	const [a] = await open(authority, ['a'], { full: () => full++ });
	a.type('😀'.repeat(MAX_DRAFT));
	await pass(1000);
	assert.equal([...a.text].length, MAX_DRAFT);
	a.view.dispatch([a.view.state.update({ changes: { from: 0, insert: 'x' } })]);
	assert.equal(full, 1);
	assert.equal([...a.text].length, MAX_DRAFT);
});

test('clearing is a change like others, so what is written at the same time stays', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	a.type('old text');
	await pass(1000);
	assert.equal(a.link.othersWrote, false);
	assert.equal(b.link.othersWrote, true);
	b.type(' new', b.text.length);
	a.link.clear();
	await pass(1000);
	same(authority, [a, b]);
	assert.equal(a.text, ' new');
	assert.equal(a.link.othersWrote, true);
});

test('what is sent is the text that the user sees, and only when the authority has it', async () => {
	const authority = new Authority();
	const [a] = await open(authority, ['a'], { latency: 100 });
	a.type('go');
	assert.equal(a.link.sendable(), undefined);
	await pass(1000);
	assert.deepEqual(a.link.sendable(), { draft: authority.id, version: authority.version, text: 'go' });
});

test('cursors that are out of the text do no harm', async () => {
	const authority = new Authority();
	const [a] = await open(authority, ['a']);
	a.link.receive({ terminal: 't1', draft: authority.id, version: 0, from: 0, updates: [], cursors: [{ client: 'z', who: 'z', person: { id: 'z' }, anchor: -5, head: 1e9 }] });
	assert.deepEqual(a.view.state.field(peers).map((c) => [c.anchor, c.head]), [[0, 0]]);
	a.view.dispatch([a.view.state.update({ effects: setPeers.of([]) })]);
});

test('when someone else changed the text is known, so that Send can wait until it was read', async () => {
	const authority = new Authority();
	const [a, b] = await open(authority, ['a', 'b'], { latency: 100 });
	a.type('mine');
	await pass(1000);
	assert.equal(a.link.changedByOthers, 0, 'the own text does not count');
	const before = Date.now();
	b.type(' and theirs', b.text.length);
	await pass(1000);
	assert.ok(a.link.changedByOthers > before);
	const at = a.link.changedByOthers;
	await pass(2000);
	assert.equal(a.link.changedByOthers, at);
});

test('who waits for the draft to be sent is in the status, and gone when the connection is', async () => {
	const authority = new Authority();
	const [a] = await open(authority, ['a']);
	const asks = [{ who: 'z', person: { id: 'rani', name: 'Rani' } }];
	a.link.receive({ terminal: 't1', draft: authority.id, version: 0, from: 0, updates: [], cursors: [], asks });
	assert.deepEqual(a.status.asks, asks);
	a.drop();
	assert.deepEqual(a.status.asks, []);
});
