// Compares the authority in Go with ChangeSet of @codemirror/state, on random changes. It is run by
// TestSameAsCodeMirror in equivalence_test.go.
//
//   node equivalence.mjs <node_modules> run <runs> <first seed>
//
// Five editors on a virtual clock send their changes to the authority in Go, over stdout and stdin, one
// request and one answer per line. Every change and cursor that Go has mapped is compared with the same
// computation in JavaScript, and at the end every editor has to show the text of Go. The editors receive
// updates one by one, the way @codemirror/collab rebases one update.
//
//   node equivalence.mjs <node_modules> cases <count>
//
// writes single cases with the results of JavaScript, for testdata/cases.json.
import { strict as assert } from 'node:assert';
import { createInterface } from 'node:readline';
import { pathToFileURL } from 'node:url';
import { join } from 'node:path';
import { rng, changes, text, boundary } from './random.mjs';

const [modules, mode, count = '100', first = '1'] = process.argv.slice(2);
const load = (name) => import(pathToFileURL(join(modules, '@codemirror', name, 'dist', 'index.js')));
const { EditorState, ChangeSet, Text, Transaction } = await load('state');
const { history, undo, redo } = await load('commands');

// rebaseEach is the mapping of the authority: over one update after the other.
function rebaseEach(sent, over, cursor) {
  let ups = sent;
  for (const { changes: accepted } of over) {
    let other = accepted.desc;
    ups = ups.map((u) => {
      const mapped = u.map(other);
      other = other.mapDesc(u, true);
      return mapped;
    });
    if (cursor) cursor = { anchor: other.mapPos(cursor.anchor), head: other.mapPos(cursor.head) };
  }
  return [ups, cursor];
}

function makeCases(n) {
  const out = [];
  for (let seed = 1; seed <= n; seed++) {
    const r = rng(seed);
    let doc = '';
    for (let i = r.int(12); i > 0; i--) doc += text(r);
    const old = Text.of(doc.split('\n'));
    const a = ChangeSet.of(changes(r, doc), doc.length);
    const b = ChangeSet.of(changes(r, doc), doc.length);
    const aOverB = a.map(b);
    const bOverA = b.map(a.desc, true);
    const positions = Array.from({ length: 4 }, () => r.int(doc.length + 1));
    out.push({
      doc, a: a.toJSON(), b: b.toJSON(), aOverB: aOverB.toJSON(), bOverA: bOverA.toJSON(),
      result: aOverB.apply(b.apply(old)).toString(),
      positions, mapped: positions.map((p) => a.mapPos(p)),
    });
  }
  return out;
}

async function compare(runs, firstSeed) {
  const lines = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
  const ask = async (request) => {
    process.stdout.write(JSON.stringify(request) + '\n');
    const { value, done } = await lines.next();
    assert(!done, 'the authority ended');
    return JSON.parse(value);
  };
  const total = { runs: 0, updates: 0, pushes: 0, rebased: 0, undo: 0, drops: 0, takes: 0, takeRefused: 0, resets: 0 };

  async function run(seed) {
    const r = rng(seed);
    let now = 0, order = 0;
    const queue = [];
    const at = (t, fn) => queue.push({ t, o: order++, fn });
    await ask({ op: 'new' });
    const ref = { doc: Text.empty, log: [], cursors: new Map() };
    const create = (doc) => EditorState.create({ doc, extensions: [history()] });
    const clients = [];
    for (let i = 0; i < 5; i++) {
      const c = { owner: 'device' + i, ms: r.of([1, 30, 200, 200]), link: 1, up: true, subscribed: true, busy: null, lastUp: 0, lastDown: 0, cursor: null, i };
      c.id = (await ask({ op: 'join', owner: c.owner })).client;
      c.state = create('');
      c.version = 0;
      c.unsent = [];
      clients.push(c);
    }
    const send = (c, dir, fn) => {
      if (!c.up) return;
      const link = c.link;
      const t = (c[dir] = Math.max(c[dir], now + c.ms * (0.8 + 0.4 * r())));
      at(t, async () => { if (c.link === link) await fn(); });
    };
    // One update of the authority: the own one confirms, another one moves what is not sent yet.
    const receiveOne = (c, update) => {
      c.version++;
      if (update.client === c.id) {
        c.unsent.shift();
        return;
      }
      let changes = ChangeSet.fromJSON(update.changes);
      c.unsent = c.unsent.map((mine) => {
        const mapped = mine.map(changes);
        changes = changes.map(mine, true);
        return mapped;
      });
      c.state = c.state.update({ changes, annotations: Transaction.addToHistory.of(false) }).state;
    };
    const receive = (c, from, updates) => {
      assert(from <= c.version, `seed ${seed}: a gap`);
      const fresh = updates.slice(c.version - from);
      for (const u of fresh) receiveOne(c, u);
      // The own updates are the answer to a push.
      if (c.busy != null && c.version >= c.busy.after && fresh.some((u) => u.client === c.id)) c.busy = null;
    };
    // accepted keeps what Go has made of a push, and tells everybody.
    const accepted = (from, updates) => {
      for (const u of updates) {
        const set = ChangeSet.fromJSON(u.changes);
        ref.doc = set.apply(ref.doc);
        ref.log.push({ client: u.client, changes: set });
        for (const [id, p] of ref.cursors) ref.cursors.set(id, { anchor: set.mapPos(p.anchor), head: set.mapPos(p.head) });
      }
      total.updates += updates.length;
      if (!updates.length) return;
      for (const c of clients) if (c.subscribed) send(c, 'lastDown', () => { receive(c, from, updates); push(c); });
    };
    const authority = async (c, message) => {
      const from = ref.log.length;
      const sent = message.changes.map((j) => ChangeSet.fromJSON(j));
      const a = await ask({ op: 'push', owner: c.owner, ...message });
      assert.equal(a.error, undefined, `seed ${seed}: ${a.error} ${JSON.stringify(message)}`);
      total.pushes++;
      if (message.version !== from) total.rebased++;
      const [want, cursor] = rebaseEach(sent, ref.log.slice(message.version), message.cursor);
      assert.deepEqual(a.updates.map((u) => JSON.stringify(u.changes)), want.map((u) => JSON.stringify(u.toJSON())), `seed ${seed}: rebase`);
      accepted(from, a.updates);
      if (cursor) ref.cursors.set(message.client, cursor);
      assert.deepEqual(a.cursors ?? {}, Object.fromEntries(ref.cursors), `seed ${seed}: cursors`);
      send(c, 'lastDown', () => { if (c.busy && !message.changes.length) c.busy = null; push(c); });
    };
    const push = (c) => {
      if (!c.up || c.busy) return;
      const ups = c.unsent.slice(0, 200);
      if (!ups.length && !c.cursor) return;
      // The cursor belongs to the text after all of the updates.
      const head = c.state.selection.main;
      const message = { client: c.id, version: c.version, changes: ups.map((u) => u.toJSON()) };
      if (ups.length === c.unsent.length) message.cursor = { anchor: head.anchor, head: head.head };
      c.cursor = null;
      c.busy = { after: c.version + ups.length };
      send(c, 'lastUp', () => authority(c, message));
    };
    const subscribe = (c) => {
      c.busy = { after: Infinity };
      const version = c.version;
      send(c, 'lastUp', async () => {
        const a = await ask({ op: 'since', version });
        c.subscribed = true;
        send(c, 'lastDown', () => {
          c.busy = null;
          if (a.reset) {
            total.resets++;
            c.state = create(a.text);
            c.version = a.version;
            c.unsent = [];
          } else receive(c, version, a.updates ?? []);
          push(c);
        });
      });
    };
    const edit = (c) => {
      let tr;
      if (r() < 0.08) {
        if ((r() < 0.7 ? undo : redo)({ state: c.state, dispatch: (t) => { tr = t; } })) total.undo++;
      } else {
        const doc = c.state.doc.toString();
        const spec = changes(r, doc);
        if (spec.length) tr = c.state.update({ changes: spec, userEvent: 'input.type' });
      }
      if (!tr) return;
      // Whole characters, as the editor has to make sure of.
      let whole = true;
      tr.changes.iterChanges((from, to) => {
        const doc = tr.startState.doc.toString();
        if (boundary(doc, from) !== from || boundary(doc, to) !== to) whole = false;
      }, true);
      if (!whole) return;
      c.unsent.push(tr.changes);
      const n = tr.newDoc.length;
      c.state = tr.state.update({ selection: { anchor: r.int(n + 1), head: r.int(n + 1) } }).state;
      push(c);
    };
    const end = 3000;
    for (const c of clients) {
      const type = () => {
        if (now >= end) return;
        edit(c);
        at(now + (-Math.log(1 - r()) * 1000) / 5, type);
      };
      at(r() * 200, type);
      const cut = () => {
        if (now >= end) return;
        c.up = c.subscribed = false;
        c.link++;
        c.busy = null;
        total.drops++;
        at(now + 50 + r() * 1500, () => {
          c.up = true;
          c.lastDown = c.lastUp = now;
          subscribe(c);
        });
      };
      at(-Math.log(1 - r()) * 4000, cut);
    }
    // Somebody sends or clears now and then, with the text that they see.
    const press = () => {
      if (now >= end) return;
      const c = r.of(clients);
      if (c.up && !c.unsent.length && c.state.doc.length) {
        const seen = c.state.doc.toString();
        const message = { op: 'take', version: c.version, seen };
        send(c, 'lastUp', async () => {
          const from = ref.log.length;
          const a = await ask(message);
          if (a.error) { total.takeRefused++; return; }
          total.takes++;
          assert.equal(a.taken, seen, `seed ${seed}: took what was not seen`);
          accepted(from, a.updates);
        });
      }
      at(now + 300 + r() * 1500, press);
    };
    at(800, press);
    while (queue.length) {
      let best = 0;
      for (let i = 1; i < queue.length; i++) if (queue[i].t < queue[best].t || (queue[i].t === queue[best].t && queue[i].o < queue[best].o)) best = i;
      const [e] = queue.splice(best, 1);
      now = e.t;
      assert(now < end + 60000, `seed ${seed}: does not end`);
      await e.fn();
    }
    const a = await ask({ op: 'text' });
    assert.equal(a.text ?? '', ref.doc.toString(), `seed ${seed}: Go and ChangeSet.apply`);
    for (const c of clients) {
      assert.equal(c.unsent.length, 0, `seed ${seed}: a change was never sent`);
      assert.equal(c.state.doc.toString(), a.text ?? '', `seed ${seed}: an editor differs`);
    }
    total.runs++;
  }

  for (let seed = firstSeed; seed < firstSeed + runs; seed++) await run(seed);
  process.stdout.write(JSON.stringify({ op: 'done', total }) + '\n');
  process.stdin.destroy();
}

if (mode === 'cases') process.stdout.write('[\n' + makeCases(+count).map((c) => JSON.stringify(c)).join(',\n') + '\n]\n');
else await compare(+count, +first);
