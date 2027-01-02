import { tick } from 'svelte';
import { errorText } from '#lib/domain/errors.ts';
import { keyOf } from '#lib/domain/focus.ts';
import type { BoardDraft, IssueEvent, IssueOpen } from '#lib/domain/types.ts';
import { linkOf } from '#lib/domain/wiki.ts';
import { BoardService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';
import { boards } from '#lib/state/board.svelte.ts';
import { DraftKeeper } from '#lib/state/drafts.ts';
import { shell } from '#lib/state/shell.svelte.ts';
import { wiki } from '#lib/state/wiki.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** How many images stay in memory. */
const IMAGES = 40;

/** What the user writes. tag and base say what it started from. */
interface Editing {
	account: string;
	org: string;
	id: string;
	tag: string;
	base: number;
	title: string;
	text: string;
}

const draft = (d: Partial<BoardDraft> & Pick<BoardDraft, 'kind' | 'on'>): BoardDraft => ({ tag: '', base: 0, title: '', body: '', ...d, time: new Date().toISOString() });

/** The issue that is open next to the board. */
class IssueDetail {
	id = $state('');
	#open = $state.raw<IssueOpen>();
	/** As on the board, also what the server has not answered yet. */
	issue = $derived(this.#open && boards.overlay(this.#open.issue));
	open = $derived(this.#open);
	error = $state('');
	/** It was deleted, or is on another computer only. */
	missing = $state(false);
	said = $state('');

	editing = $state<Editing>();
	/** What somebody else has saved meanwhile. The user has to see it before they can save. */
	theirs = $state.raw<IssueOpen>();
	saving = $state(false);

	comment = $state('');
	sending = $state(false);
	/** The own comment that is being changed. */
	changing = $state<{ id: string; text: string }>();
	/** An image that is shown on its own. */
	zoomed = $state.raw<{ id: string; name: string }>();

	/** The text that was not saved, if the user is not writing now. */
	unsaved = $derived(this.editing ? undefined : this.#open?.drafts?.find((d) => d.kind === 'text'));

	#turn = 0;
	#from = '';
	readonly #keeper = new DraftKeeper((e) => (this.error = errorText(e)));
	readonly #images = new Map<string, Promise<string>>();

	/** Follows the issue while the boards are on display. */
	connect() {
		$effect(() => {
			const from = `${keyOf(boards.place)} ${boards.view?.board ?? ''}`;
			// Another board has other issues. Before the first answer, nothing is known yet.
			if (boards.view && from !== this.#from) {
				if (this.#from) this.close();
				this.#from = from;
			}
		});
		const off = on('board', ({ data }) => {
			if (this.id && keyOf(data) === keyOf(boards.place)) void this.load();
		});
		return () => {
			off();
			void this.#keeper.now();
		};
	}

	async show(id: string) {
		if (id === this.id) return;
		this.close();
		this.id = id;
		await this.load();
		this.comment = this.#draftOf('comment', id)?.body ?? '';
	}

	/** What is being written stays as a draft. */
	close() {
		void this.#keeper.now();
		this.#turn++;
		this.id = this.error = this.said = this.comment = '';
		this.#open = this.editing = this.theirs = this.changing = this.zoomed = undefined;
		this.missing = false;
	}

	#draftOf(kind: string, on: string) {
		return this.#open?.drafts?.find((d) => d.kind === kind && d.on === on);
	}

	async load() {
		const [place, id] = [boards.place, this.id];
		const turn = ++this.#turn;
		if (!place || !id) return;
		try {
			const open = await BoardService.Open(place.account, place.org, id);
			if (turn !== this.#turn) return;
			this.#open = open;
			this.missing = false;
		} catch (e) {
			if (turn !== this.#turn) return;
			this.missing = true;
			this.error = errorText(e);
		}
	}

	/** Runs something for this issue, shows why it has failed, and whether it was done. */
	async attempt(action: (account: string, org: string) => Promise<unknown>): Promise<boolean> {
		const place = boards.place;
		if (!place) return false;
		this.error = this.said = '';
		try {
			await action(place.account, place.org);
			return true;
		} catch (e) {
			this.error = errorText(e);
			return false;
		}
	}

	edit() {
		const open = this.#open;
		if (!open || !boards.place) return;
		const { account, org } = boards.place;
		const from = this.#draftOf('text', open.issue.id) ?? { tag: open.tag, base: open.issue.revision ?? 0, title: open.issue.title ?? '', body: open.issue.body ?? '' };
		this.editing = { account, org, id: open.issue.id, tag: from.tag, base: from.base, title: from.title, text: from.body };
		this.theirs = undefined;
		this.said = '';
	}

	/** Whether what is being written differs from the issue. */
	get changed() {
		const [e, i] = [this.editing, this.#open?.issue];
		return !!e && (e.title !== (i?.title ?? '') || e.text !== (i?.body ?? ''));
	}

	write(change: Partial<Pick<Editing, 'title' | 'text'>>) {
		const e = this.editing;
		if (!e) return;
		Object.assign(e, change);
		this.#keep(e);
	}

	#keep(e: Editing) {
		this.#keeper.later('text', () => BoardService.KeepDraft(e.account, e.org, draft({ kind: 'text', on: e.id, tag: e.tag, base: e.base, title: e.title, body: e.text })));
	}

	async save() {
		const e = this.editing;
		if (!e || this.saving) return;
		const { title, text } = e;
		this.saving = true;
		try {
			await this.#keeper.now();
			await this.attempt(async () => {
				const saved = await BoardService.SaveText(e.account, e.org, e.id, e.tag, { base: e.base, title, body: text });
				if (this.editing !== e) return void (await this.load());
				if (saved.newer) {
					this.theirs = saved.newer;
					// From here on, the user has seen it.
					e.tag = saved.newer.tag;
					e.base = saved.newer.issue.revision ?? 0;
					this.#keep(e);
					return;
				}
				this.theirs = undefined;
				e.base = saved.revision;
				await this.load();
				// Something can have been typed meanwhile.
				if (e.title !== title || e.text !== text) return this.#keep(e);
				this.editing = undefined;
				this.said = t('Saved.');
			});
		} finally {
			this.saving = false;
		}
	}

	/** Takes what somebody else has saved instead. */
	useTheirs() {
		const [e, theirs] = [this.editing, this.theirs];
		if (!e || !theirs) return;
		void this.#drop('text', e.id, () => (this.editing = this.theirs = undefined));
	}

	async #drop(kind: string, on: string, then: () => void) {
		await this.#keeper.forget(kind);
		await this.attempt((account, org) => BoardService.DropDraft(account, org, kind, on));
		then();
		await this.load();
	}

	discard() {
		const id = this.id;
		const drop = () => this.#drop('text', id, () => (this.editing = this.theirs = undefined));
		if (this.editing && !this.changed) return void drop();
		shell.question = { title: t('Discard your changes?'), description: t('This cannot be undone.'), action: t('Discard'), run: drop };
	}

	/** Saves what an old version says as the newest one. */
	async restore(e: IssueEvent) {
		const open = this.#open;
		if (!open) return false;
		return this.attempt(async (account, org) => {
			const saved = await BoardService.SaveText(account, org, open.issue.id, open.tag, { base: open.issue.revision ?? 0, title: e.title ?? '', body: e.body ?? '' });
			await this.load();
			if (saved.newer) throw new Error(t('Somebody saved this first. Look at the history again.'));
			this.said = t('Saved.');
		});
	}

	writeComment(text: string) {
		this.comment = text;
		const [place, id] = [boards.place, this.id];
		if (!place) return;
		this.#keeper.later('comment', () => (text.trim() ? BoardService.KeepDraft(place.account, place.org, draft({ kind: 'comment', on: id, body: text })) : BoardService.DropDraft(place.account, place.org, 'comment', id)));
	}

	/** Without an answer, the comment stays where it is. Sending it again does not add it twice. */
	async send() {
		const [id, text] = [this.id, this.comment];
		if (!text.trim() || this.sending) return;
		this.sending = true;
		try {
			await this.#keeper.now();
			const sent = await this.attempt((account, org) => BoardService.AddComment(account, org, id, text));
			if (this.id !== id) return;
			if (sent) this.comment = '';
			await this.load();
		} finally {
			this.sending = false;
		}
	}

	editComment(id: string, body: string) {
		this.changing = { id, text: this.#draftOf('edit', id)?.body ?? body };
	}

	writeChange(text: string) {
		const [place, c] = [boards.place, this.changing];
		if (!place || !c) return;
		c.text = text;
		this.#keeper.later('edit', () => BoardService.KeepDraft(place.account, place.org, draft({ kind: 'edit', on: c.id, body: text })));
	}

	async saveChange() {
		const c = this.changing;
		if (!c?.text.trim() || this.sending) return;
		this.sending = true;
		try {
			await this.#keeper.now();
			if (await this.attempt((account, org) => BoardService.SaveComment(account, org, c.id, c.text))) this.changing = undefined;
			await this.load();
		} finally {
			this.sending = false;
		}
	}

	cancelChange() {
		const c = this.changing;
		if (c) void this.#drop('edit', c.id, () => (this.changing = undefined));
	}

	askDeleteComment(id: string) {
		shell.question = {
			title: t('Delete this comment?'),
			description: t('This cannot be undone.'),
			action: t('Delete'),
			run: async () => {
				if (!boards.place) return;
				await BoardService.DeleteComment(boards.place.account, boards.place.org, id);
				await this.load();
			}
		};
	}

	/** An image as an address for the page. The same one is only asked for once. */
	image(id: string): Promise<string> {
		const place = boards.place;
		if (!place) return Promise.reject(new Error());
		const key = `${keyOf(place)} ${id}`;
		let image = this.#images.get(key);
		if (image) return image;
		image = BoardService.Image(place.account, place.org, id);
		this.#images.set(key, image);
		for (const old of this.#images.keys()) {
			if (this.#images.size <= IMAGES) break;
			this.#images.delete(old);
		}
		image.catch(() => this.#images.delete(key));
		return image;
	}

	askWipeImage(id: string) {
		shell.question = {
			title: t('Delete this image forever?'),
			description: t('It also leaves the history, and this cannot be undone.'),
			action: t('Delete forever'),
			run: async () => {
				const place = boards.place;
				if (!place) return;
				await BoardService.WipeImage(place.account, place.org, id);
				this.#images.delete(`${keyOf(place)} ${id}`);
				this.zoomed = undefined;
				await this.load();
			}
		};
	}

	/** Goes where a link of a text leads, also to a page of the wiki. */
	async follow(address: string, text: string) {
		const to = linkOf(address);
		if (!to || 'part' in to && !('page' in to)) return;
		if (!('page' in to)) return wiki.follow(address, text);
		shell.wikiOpen = true;
		// The wiki first goes to the page that was open last.
		await tick();
		await wiki.select(to.page, to.part);
	}
}

export const detail = new IssueDetail();
