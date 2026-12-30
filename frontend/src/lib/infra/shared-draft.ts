/**
 * Connects @codemirror/collab to the shared draft of a session, see DraftState in Go. The computer that runs
 * the session is the authority: it orders what everyone writes. This file has no view, so that it can be
 * tested without a browser. editor.ts draws the editor.
 */
import { collab, getSyncedVersion, receiveUpdates, sendableUpdates } from '@codemirror/collab';
import {
	ChangeSet,
	Compartment,
	EditorState,
	StateEffect,
	StateField,
	Text,
	Transaction,
	type Extension
} from '@codemirror/state';
import type { DraftCursor, DraftOpenArgs, DraftPushArgs, DraftRequest, DraftState, DraftUpdate } from '#lib/domain/types.ts';
import { t } from '#lib/domain/i18n/index.ts';

export type { DraftCursor, DraftRequest, DraftState };

/** The most characters that the editor lets a draft have, the same as MaxDraft in Go. */
export const MAX_DRAFT = 20_000;
/** The least time between two pushes, because the authority ends the connection of who sends much more often. */
const PUSH_EVERY = 100;
/** How long the own changes can take to come back before the draft is opened again. */
const ECHO_TIMEOUT = 5000;
/** What one push can have, somewhat below what the authority allows. */
const PUSH_UPDATES = 200;
const PUSH_BYTES = 200 * 1024;

/** The operations of the app for one draft. */
export interface DraftHost {
	open(args: DraftOpenArgs): Promise<DraftState>;
	push(args: DraftPushArgs): Promise<unknown>;
	close(terminal: string): Promise<unknown>;
}

/** What the link needs of an EditorView. */
export interface DraftView {
	readonly state: EditorState;
	setState(state: EditorState): void;
	dispatch(transactions: Transaction[]): void;
}

export interface DraftStatus {
	/** offline means that the draft cannot be reached, so it cannot be written in. */
	connection: 'opening' | 'online' | 'offline';
	/** The authority does not let this user write. */
	denied: boolean;
	/** Why the draft could not be reached. */
	error: string;
	/** Text of this user that did not make it into the draft, "" for none. */
	aside: string;
	/** Where the others are, in the text of this editor. */
	cursors: DraftCursor[];
	/** Everything that this user wrote is in the draft. */
	synced: boolean;
	/** The draft has no text. */
	empty: boolean;
	/** Who waits for the draft to be sent. */
	asks: DraftRequest[];
}

export interface DraftLinkOptions {
	terminal: string;
	host: DraftHost;
	view: DraftView;
	/** Of the view, which every new state gets. */
	extensions?: Extension;
	/** Makes the view read-only, or not. */
	lock?(readOnly: boolean): Extension;
	/** Whether an input method is putting a character together. Changes of others wait until it is done. */
	composing?(): boolean;
	/** Something was not added, because the draft would have become too long. */
	full?(): void;
	status(status: DraftStatus): void;
}

/** Moves the cursors of the others. */
export const setPeers = StateEffect.define<DraftCursor[]>();

/** The cursors of the others. They move with the text until the authority says where they are. */
export const peers = StateField.define<DraftCursor[]>({
	create: () => [],
	update(list, tr) {
		for (const effect of tr.effects) if (effect.is(setPeers)) return effect.value;
		if (!tr.docChanged) return list;
		return list.map((c) => ({ ...c, anchor: tr.changes.mapPos(c.anchor), head: tr.changes.mapPos(c.head) }));
	}
});

/**
 * The transactions for updates of the authority, one for each. The library composes a list before it maps
 * over it, and the result of a mapping depends on how the changes were grouped, so the editors and the
 * authority all take one at a time.
 */
export function receiveEach(state: EditorState, updates: readonly DraftUpdate[]): Transaction[] {
	return updates.map((u) => {
		const tr = state.update(receiveUpdates(state, [{ clientID: u.client, changes: ChangeSet.fromJSON(u.changes) }]));
		state = tr.state;
		return tr;
	});
}

/** Whether position i is between the two halves of a character. */
const splits = (doc: Text, i: number) =>
	i > 0 &&
	i < doc.length &&
	(doc.sliceString(i, i + 1).charCodeAt(0) & 0xfc00) === 0xdc00 &&
	(doc.sliceString(i - 1, i).charCodeAt(0) & 0xfc00) === 0xd800;

/** Half a character becomes U+FFFD, which has the same length. */
const whole = (text: string) => text.replace(/[\uD800-\uDFFF]/gu, '\uFFFD');

/**
 * Keeps every section of a change on whole characters, which the authority requires: what another editor
 * inserts where two sections meet must not come between the halves of a pair. A change that the browser or
 * a program makes otherwise is written again as whole ranges.
 */
export const wellFormed = EditorState.transactionFilter.of((tr) => {
	if (!tr.docChanged) return tr;
	const before = tr.startState.doc,
		after = tr.newDoc;
	let clean = true;
	tr.changes.iterChanges((from, to, _fromB, _toB, inserted) => {
		const text = inserted.toString();
		if (splits(before, from) || splits(before, to) || whole(text) !== text) clean = false;
	}, true);
	if (clean) return tr;
	const ranges: { from: number; to: number; fromB: number; toB: number }[] = [];
	tr.changes.iterChangedRanges((from, to, fromB, toB) => {
		while (splits(before, from) || splits(after, fromB)) from--, fromB--;
		while (splits(before, to) || splits(after, toB)) to++, toB++;
		const last = ranges.at(-1);
		if (last && from <= last.to) Object.assign(last, { to, toB });
		else ranges.push({ from, to, fromB, toB });
	});
	return {
		changes: ranges.map((r) => ({ from: r.from, to: r.to, insert: whole(after.sliceString(r.fromB, r.toB)) })),
		selection: tr.newSelection,
		effects: tr.effects,
		userEvent: tr.annotation(Transaction.userEvent),
		scrollIntoView: tr.scrollIntoView
	};
});

const characters = (doc: Text) => [...doc.toString()].length;

/**
 * Refuses what the user adds to a draft that has max characters. What others write is not filtered, so two
 * large pastes at the same time can go over it, and sending then has to refuse.
 */
export const capped = (max: number, refused?: () => void) =>
	EditorState.changeFilter.of((tr) => {
		const length = tr.newDoc.length;
		if (length <= max || length <= tr.startState.doc.length || characters(tr.newDoc) <= max) return true;
		refused?.();
		return false;
	});

/** The code of an error of the app, such as "behind". */
const codeOf = (e: unknown) => (e as { cause?: { code?: unknown } } | null)?.cause?.code;

/**
 * One editor of a shared draft. It opens the draft, sends what the user writes, one push at a time, and takes
 * in what the authority says. The app gives it the "draft" events of its terminal with receive, and tells it
 * when the connection with the other computer ends and is back.
 */
export class DraftLink {
	#o: DraftLinkOptions;
	#lock = new Compartment();
	/** "" until the draft has been opened. */
	#draft = '';
	#client = '';
	/** Cannot be written in, because the draft is not reached. */
	#locked = true;
	#denied = false;
	#suspended = true;
	#destroyed = false;
	/** Counts the openings, so that the answers to earlier ones are left alone. */
	#generation = 0;
	#opening = false;
	/** Events that came before the answer to opening. */
	#early: DraftState[] = [];
	/** What has arrived and waits for the input method. */
	#queue: { state: DraftState; answer: boolean }[] = [];
	#inFlight = false;
	/** A push with changes is out, and they have not come back yet. */
	#waiting = false;
	#cursorDirty = false;
	#pushed = 0;
	#openFailures = 0;
	#pushFailures = 0;
	#error = '';
	#aside = '';
	#others = false;
	#othersAt = 0;
	#asks: DraftRequest[] = [];
	#cursors: DraftCursor[] = [];
	#said = '';
	#closing: Promise<unknown> = Promise.resolve();
	#push?: ReturnType<typeof setTimeout>;
	#retry?: ReturnType<typeof setTimeout>;
	#echo?: ReturnType<typeof setTimeout>;

	constructor(options: DraftLinkOptions) {
		this.#o = options;
		options.view.setState(this.#make('', 0, 'new'));
	}

	get readOnly() {
		return this.#locked || this.#denied;
	}

	/** Whether the draft can have text that others wrote, so that clearing it takes away more than the user's own. */
	get othersWrote() {
		return this.#others && this.#o.view.state.doc.length > 0;
	}

	/** When the text was last changed by someone else, as Date.now() counts, and 0 if it was not. */
	get changedByOthers() {
		return this.#othersAt;
	}

	/** What sending takes: the version and all of the text that the user sees, if both are what the authority has. */
	sendable(): { draft: string; version: number; text: string } | undefined {
		const { state } = this.#o.view;
		if (this.readOnly || !this.#draft || sendableUpdates(state).length || this.#queue.length) return;
		return { draft: this.#draft, version: getSyncedVersion(state), text: state.doc.toString() };
	}

	/** Takes away all of the text that the user sees. What others write at the same moment stays. */
	clear() {
		const { view } = this.#o;
		if (this.readOnly || !view.state.doc.length) return;
		view.dispatch([view.state.update({ changes: { from: 0, to: view.state.doc.length }, userEvent: 'delete.clear' })]);
		this.edited();
	}

	dismissAside() {
		this.#aside = '';
		this.#say();
	}

	/** Opens the draft, or goes on with it after suspend. */
	resume() {
		if (this.#destroyed || !this.#suspended) return;
		this.#suspended = false;
		this.#denied = false;
		this.#openFailures = 0;
		void this.#open();
	}

	/** Leaves the draft, so that the others see no cursor here. The text and what is not sent yet are kept. */
	suspend() {
		if (this.#destroyed || this.#suspended) return;
		const last = this.#ready() && sendableUpdates(this.#o.view.state).length ? this.#send() : undefined;
		this.#suspended = true;
		this.#stop();
		this.#closing = Promise.resolve(last)
			.then(() => this.#o.host.close(this.#o.terminal))
			.catch(() => {});
		this.#setLocked(true);
		this.#say();
	}

	destroy() {
		this.suspend();
		this.#destroyed = true;
	}

	/** The connection with the computer of the draft has ended. */
	disconnected() {
		if (this.#suspended || (this.#locked && !this.#opening)) return;
		this.#stop();
		this.#lost();
		this.#say();
	}

	/** The connection is back. */
	connected() {
		if (this.#suspended || !this.#locked || this.#opening) return;
		this.#openFailures = 0;
		void this.#open();
	}

	/** The user has changed the text or moved the cursor. */
	edited() {
		if (!this.#o.view.state.doc.length) this.#others = false;
		this.#cursorDirty = true;
		this.#schedule();
		this.#say();
	}

	/** The input method is done. */
	composed() {
		this.#drain();
	}

	/** Takes a "draft" event of this terminal. */
	receive(state: DraftState) {
		if (this.#suspended || state.terminal !== this.#o.terminal) return;
		if (this.#opening) this.#early.push(state);
		else if (!this.#locked || this.#queue.length) {
			this.#queue.push({ state, answer: false });
			this.#drain();
		}
	}

	#make(text: string, version: number, client: string, selection?: { anchor: number; head: number }) {
		const doc = Text.of(text.split('\n'));
		const at = (pos: number) => Math.min(pos, doc.length);
		return EditorState.create({
			doc,
			selection: selection && { anchor: at(selection.anchor), head: at(selection.head) },
			extensions: [
				collab({ startVersion: version, clientID: client }),
				wellFormed,
				capped(MAX_DRAFT, () => this.#o.full?.()),
				peers,
				this.#lock.of(this.#o.lock?.(this.readOnly) ?? []),
				this.#o.extensions ?? []
			]
		});
	}

	#setLocked(locked: boolean) {
		this.#locked = locked;
		this.#relock();
	}

	#relock() {
		const { view, lock } = this.#o;
		if (lock) view.dispatch([view.state.update({ effects: this.#lock.reconfigure(lock(this.readOnly)) })]);
	}

	/** Without the draft, nothing can be written, and where the others are is not known. */
	#lost() {
		this.#setLocked(true);
		this.#showPeers([]);
		this.#asks = [];
	}

	/** Gives up on everything that is under way. */
	#stop() {
		this.#generation++;
		this.#opening = false;
		this.#waiting = false;
		this.#early = [];
		this.#queue = [];
		clearTimeout(this.#push);
		clearTimeout(this.#retry);
		clearTimeout(this.#echo);
		this.#push = undefined;
	}

	async #open() {
		this.#stop();
		const generation = this.#generation;
		this.#opening = true;
		this.#say();
		await this.#closing;
		if (generation !== this.#generation) return;
		const { terminal, host, view } = this.#o;
		let answer: DraftState;
		try {
			answer = await host.open(
				this.#draft
					? { terminal, draft: this.#draft, version: getSyncedVersion(view.state), client: this.#client }
					: { terminal }
			);
		} catch (e) {
			if (generation !== this.#generation) return;
			this.#opening = false;
			this.#failed(e, ++this.#openFailures);
			return;
		}
		if (generation !== this.#generation) return;
		this.#opening = false;
		this.#queue = [
			{ state: answer, answer: true },
			// Those of another draft are from before.
			...this.#early.filter((e) => e.draft === answer.draft).map((state) => ({ state, answer: false }))
		];
		this.#early = [];
		this.#drain();
	}

	/** The draft cannot be reached. It is tried again, less often each time. */
	#failed(e: unknown, times: number) {
		this.#stop();
		this.#error = e instanceof Error ? e.message : String(e);
		this.#lost();
		this.#later(times);
		this.#say();
	}

	/** Opens the draft again: now the first time, and later if that keeps being needed. */
	#later(times: number) {
		clearTimeout(this.#retry);
		if (times <= 0) return void this.#open();
		this.#retry = setTimeout(() => void this.#open(), Math.min(15_000, 500 * 2 ** times));
	}

	#drain() {
		while (this.#queue.length && !this.#o.composing?.()) {
			const { state, answer } = this.#queue.shift()!;
			try {
				this.#take(state, answer);
			} catch (e) {
				this.#failed(e, ++this.#openFailures);
				return;
			}
		}
		this.#schedule();
		this.#say();
	}

	#take(state: DraftState, answer: boolean) {
		const { view } = this.#o;
		if (answer) {
			this.#locked = false;
			this.#error = '';
			this.#openFailures = 0;
		} else if (state.draft !== this.#draft) {
			return void this.#open();
		}
		const have = getSyncedVersion(view.state);
		if (state.text !== undefined && state.text !== null) {
			this.#replace(state.text, state.version, (answer && state.client) || this.#client);
		} else {
			if (answer && (state.draft !== this.#draft || state.client !== this.#client)) throw new Error(t('The draft could not be read.'));
			// A message about what the editor has already.
			if (state.version < have) return;
			if (state.from > have) return void this.#open();
			const updates = (state.updates ?? []).slice(have - state.from);
			if (updates.length) {
				view.dispatch(receiveEach(view.state, updates));
				if (updates.some((u) => u.client === this.#client)) {
					this.#waiting = false;
					clearTimeout(this.#echo);
				}
				if (updates.some((u) => u.client !== this.#client)) {
					this.#others = true;
					this.#othersAt = Date.now();
				}
				if (!view.state.doc.length) this.#others = false;
			}
		}
		this.#draft = state.draft;
		if (answer) {
			this.#client = state.client || this.#client;
			// So that the others see that somebody is here, and to learn whether this user may write.
			this.#cursorDirty = true;
			this.#relock();
		}
		this.#asks = state.asks ?? [];
		this.#showPeers(state.cursors ?? []);
	}

	/** Takes the whole text of the authority. What it does not have yet of this user's is set aside. */
	#replace(text: string, version: number, client: string) {
		const { view } = this.#o;
		const local = view.state.doc.toString();
		if (this.#draft && sendableUpdates(view.state).length && local !== text) this.#setAside(local);
		if (local !== text) {
			this.#others = text !== '';
			this.#othersAt = Date.now();
		}
		this.#waiting = false;
		clearTimeout(this.#echo);
		this.#client = client;
		view.setState(this.#make(text, version, client, view.state.selection.main));
	}

	#setAside(text: string) {
		if (text) this.#aside = this.#aside ? `${this.#aside}\n${text}` : text;
	}

	/** The cursors are at the version of the authority, so they move over what it has not seen yet. */
	#showPeers(cursors: readonly DraftCursor[]) {
		const { view } = this.#o;
		const pending = sendableUpdates(view.state);
		const length = pending[0]?.changes.length ?? view.state.doc.length;
		const at = (pos: number) => {
			let mapped = Math.max(0, Math.min(length, Math.trunc(pos) || 0));
			for (const u of pending) mapped = u.changes.mapPos(mapped);
			return mapped;
		};
		this.#cursors = cursors.map((c) => ({ ...c, anchor: at(c.anchor), head: at(c.head) }));
		view.dispatch([view.state.update({ effects: setPeers.of(this.#cursors) })]);
	}

	#ready() {
		return !this.#suspended && !this.readOnly && !this.#inFlight && !this.#waiting && !!this.#draft;
	}

	#schedule() {
		if (this.#push !== undefined || !this.#ready()) return;
		if (!this.#cursorDirty && !sendableUpdates(this.#o.view.state).length) return;
		this.#push = setTimeout(
			() => {
				this.#push = undefined;
				if (this.#ready()) void this.#send();
			},
			Math.max(0, this.#pushed + PUSH_EVERY - Date.now())
		);
	}

	async #send() {
		clearTimeout(this.#push);
		this.#push = undefined;
		const { state } = this.#o.view;
		const pending = sendableUpdates(state);
		const changes: unknown[] = [];
		let bytes = 0;
		for (const update of pending.slice(0, PUSH_UPDATES)) {
			const json = update.changes.toJSON();
			bytes += new TextEncoder().encode(JSON.stringify(json)).length;
			if (changes.length && bytes > PUSH_BYTES) break;
			changes.push(json);
		}
		// The place of the cursor is the one after all of the changes.
		const { anchor, head } = state.selection.main;
		const cursor = changes.length === pending.length ? { anchor, head } : undefined;
		this.#cursorDirty = !cursor;
		this.#waiting = changes.length > 0;
		this.#inFlight = true;
		this.#pushed = Date.now();
		const generation = this.#generation;
		try {
			await this.#o.host.push({
				terminal: this.#o.terminal,
				draft: this.#draft,
				client: this.#client,
				version: getSyncedVersion(state),
				changes,
				cursor
			});
			if (generation !== this.#generation) return;
			this.#pushFailures = 0;
			if (this.#waiting) this.#echo = setTimeout(() => void this.#open(), ECHO_TIMEOUT);
		} catch (e) {
			if (generation === this.#generation) this.#refused(e);
		} finally {
			this.#inFlight = false;
			this.#schedule();
		}
	}

	#refused(e: unknown) {
		const { view } = this.#o;
		const code = codeOf(e);
		this.#waiting = false;
		this.#cursorDirty = true;
		const unsent = sendableUpdates(view.state).length > 0;
		if (code === 'behind' || code === 'stale') {
			// The text stays, and can be written in meanwhile. The changes are sent again.
			this.#later(this.#pushFailures++);
			return;
		}
		if (code === 'no-right' || code === 'draft-long') {
			if (unsent) this.#setAside(view.state.doc.toString());
			this.#denied = code === 'no-right';
			// Without what was refused.
			this.#draft = '';
			this.#relock();
			this.#later(0);
			return;
		}
		// The authority can have refused the change itself, which must not be tried for ever.
		if (++this.#pushFailures > 3 && unsent) {
			this.#setAside(view.state.doc.toString());
			this.#draft = '';
		}
		this.#failed(e, this.#pushFailures);
	}

	#say() {
		const status: DraftStatus = {
			connection: !this.#locked ? 'online' : this.#opening ? 'opening' : 'offline',
			denied: this.#denied,
			error: this.#error,
			aside: this.#aside,
			cursors: this.#cursors,
			synced: !this.readOnly && !!this.#draft && !sendableUpdates(this.#o.view.state).length,
			empty: !this.#o.view.state.doc.length,
			asks: this.#asks
		};
		const said = JSON.stringify(status);
		if (said === this.#said) return;
		this.#said = said;
		this.#o.status(status);
	}
}
