import { SvelteSet } from 'svelte/reactivity';
import { filters, issueKey, matches, MAX_MOVE, membersOf, moved, moveRequest, noFilter, type Filter, type Move } from '#lib/domain/board.ts';
import { errorText } from '#lib/domain/errors.ts';
import { keyOf, labelOf } from '#lib/domain/focus.ts';
import { mayManage } from '#lib/domain/organizations.ts';
import type { BoardView, Card, MemberInfo } from '#lib/domain/types.ts';
import { BoardService, OrganizationsService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';
import { organizations } from '#lib/state/organizations.svelte.ts';
import { shell } from '#lib/state/shell.svelte.ts';
import { t, tn } from '#lib/domain/i18n/index.ts';

/** What can be changed of several issues at once. */
export type Part = 'kind' | 'assignee' | 'priority' | 'points' | 'epic' | 'due';

/** What an issue has of it, on a card or on its own. */
export type Parts = Partial<Pick<Card, 'kind' | 'assignee' | 'assigneeName' | 'priority' | 'points' | 'epic' | 'due' | 'labels'>>;

type Changing = { id: string; values: Parts };

/** What the server calls the value of a part. */
const valueOf = (c: Parts, part: Part) => (part === 'points' ? String(c.points ?? '') : (c[part] ?? ''));

/** The boards of the organization that the window shows. The issues are on this computer, so reading needs no server. */
class Boards {
	/** Whether there are boards in this version of the app at all. */
	shown = $state(false);

	place = $derived(organizations.focus ?? organizations.memberships[0]);
	name = $derived(this.place ? labelOf(this.place, organizations.memberships) : '');
	/** Whether the user may change a board itself. The server decides that too. */
	manages = $derived(mayManage(this.place?.role));
	/** The ID of the user on this server. */
	me = $derived(organizations.accounts.find((a) => a.id === this.place?.account)?.person.id ?? '');

	view = $state.raw<BoardView>();
	tab = $state<'board' | 'backlog' | 'trash'>('board');
	filter = $state<Filter>(noFilter());
	query = $state('');
	#hits = $state.raw<Card[]>();
	/** What the server has not answered yet. It is shown as if it was done. */
	#moving = $state.raw<Move[]>([]);
	#changing = $state.raw<Changing[]>([]);
	#members = $state.raw<MemberInfo[]>();
	/** The issues that something is done with at once. */
	readonly picked = new SvelteSet<string>();

	/** Why something that the user did has failed. */
	error = $state('');
	/** Why the boards cannot be shown. */
	problem = $state('');
	said = $state('');
	/** How far an export is. */
	exporting = $state.raw<{ done: number; all: number }>();

	creating = $state(false);
	settings = $state(false);
	/** A new issue, and what it has from the start. */
	adding = $state.raw<{ column?: string; epic?: string }>();

	list = $derived(this.view?.boards ?? []);
	board = $derived(this.list.find((b) => b.id === this.view?.board));
	columns = $derived(this.board?.columns ?? []);
	labels = $derived(this.board?.labels ?? []);
	/** Everything of the board, in its order, whatever is shown of it. */
	all = $derived(this.#after(this.view?.cards ?? []));
	epics = $derived(this.all.filter((c) => c.kind === 'epic'));
	members = $derived(membersOf(this.#members, this.view?.cards ?? []));
	/** Whether somebody has chosen to see only some of it. */
	filtered = $derived(filters(this.filter) || !!this.#hits);
	/** What is shown. A search also finds what was done long ago. */
	cards = $derived((this.#hits ? this.#after(this.#hits) : this.all).filter((c) => matches(c, this.filter)));
	/** Whether the server can be asked to change something. */
	writable = $derived(!!this.view && !this.view.old && !this.view.silent);

	#turn = 0;
	#searches = 0;
	#loading: Promise<void> = Promise.resolve();
	#queue: Promise<unknown> = Promise.resolve();
	#key = '';
	/** The board that was open last in each organization. */
	readonly #last = new Map<string, string>();
	#chosen = '';

	/** Asks once whether there is anything to show. */
	async find() {
		this.shown = await BoardService.Shown().catch(() => false);
	}

	/** Follows the boards while they are on display. */
	connect() {
		$effect(() => {
			const key = keyOf(this.place);
			if (key !== this.#key) this.#switch(key);
			void this.load();
			void this.#loadMembers();
		});
		const offs = [
			on('board', ({ data }) => {
				if (keyOf(data) === keyOf(this.place)) void this.load();
			}),
			on('organizations', () => void this.#loadMembers()),
			on('board-export', ({ data }) => (this.exporting = this.exporting && data))
		];
		return () => offs.forEach((off) => off());
	}

	#switch(key: string) {
		this.#last.set(this.#key, this.#chosen);
		this.#key = key;
		this.#chosen = this.#last.get(key) ?? '';
		this.view = this.#members = this.adding = undefined;
		this.error = this.problem = this.said = '';
		this.creating = this.settings = false;
		this.#reset();
	}

	#reset() {
		this.filter = noFilter();
		this.#hits = undefined;
		this.query = '';
		this.#moving = [];
		this.#changing = [];
		this.picked.clear();
		if (this.tab === 'trash') this.tab = 'board';
	}

	async choose(id: string) {
		if (id === this.#chosen && this.view?.board === id) return;
		this.#chosen = id;
		this.#reset();
		await this.load();
	}

	#after(cards: readonly Card[]): Card[] {
		let out = cards.map((c) => this.overlay(c));
		for (const m of this.#moving) out = moved(out, m, this.columns);
		return out;
	}

	/** An issue with what the user has just changed of it. */
	overlay<T extends { id: string }>(issue: T): T {
		for (const c of this.#changing) if (c.id === issue.id) issue = { ...issue, ...c.values };
		return issue;
	}

	/** Once it is done, the page has what the app knows at that time, also if another call came in between. */
	load(): Promise<void> {
		return (this.#loading = this.#load());
	}

	async #load(): Promise<void> {
		const place = this.place;
		const turn = ++this.#turn;
		if (!place) return;
		try {
			const view = await BoardService.Look(place.account, place.org, this.#chosen);
			if (turn !== this.#turn) return this.#loading;
			this.view = view;
			this.#chosen = view.board;
			const there = new Set(view.cards?.map((c) => c.id));
			for (const id of this.picked) if (!there.has(id)) this.picked.delete(id);
			this.problem = '';
			if (this.query.trim()) await this.search(this.query);
		} catch (e) {
			if (turn === this.#turn) this.problem = errorText(e);
		}
	}

	/** Without an answer, the names on the cards are all that is known. */
	async #loadMembers() {
		const place = this.place;
		if (!place) return;
		const details = await OrganizationsService.Organization(place.account, place.org).catch(() => undefined);
		if (details && keyOf(place) === keyOf(this.place)) this.#members = details.list ?? [];
	}

	/** Runs something for the organization on display, and shows why it has failed. */
	async attempt<T>(action: (account: string, org: string) => Promise<T>): Promise<T | undefined> {
		const place = this.place;
		if (!place) return;
		this.error = this.said = '';
		try {
			return await action(place.account, place.org);
		} catch (e) {
			this.error = errorText(e);
		}
	}

	async search(query: string) {
		this.query = query;
		const turn = ++this.#searches;
		const board = this.view?.board;
		if (!query.trim() || !board) return void (this.#hits = undefined);
		const hits = await this.attempt((account, org) => BoardService.Search(account, org, board, query));
		if (turn === this.#searches) this.#hits = hits ?? [];
	}

	clear() {
		this.filter = noFilter();
		void this.search('');
	}

	/** Shows the cards at their new place at once, and where they are after all if the server refuses it. */
	move(m: Move | undefined): Promise<void> {
		const board = this.view?.board;
		if (!m?.ids.length || !board || !this.writable) return Promise.resolve();
		// What the user has seen is what the server compares. A card that is still moving gets its place when its turn comes.
		const waiting = new Set(this.#moving.flatMap((o) => o.ids));
		const now = this.cards;
		const seen = new Map(m.ids.filter((id) => !waiting.has(id)).map((id) => [id, now.find((c) => c.id === id)?.column ?? '']));
		this.#moving = [...this.#moving, m];
		const run = async () => {
			await this.attempt(async (account, org) => {
				if (board !== this.view?.board) return;
				const known = this.#hits ?? this.view.cards ?? [];
				for (let at = 0; at < m.ids.length; at += MAX_MOVE) {
					// Those behind the first ones follow the last of them.
					const part: Move = { ...m, ids: m.ids.slice(at, at + MAX_MOVE) };
					if (at && !m.before && m.after) part.after = m.ids[at - 1];
					const request = moveRequest(known, part);
					for (const i of request.issues ?? []) i.from = seen.get(i.id) ?? i.from;
					await BoardService.Move(account, org, board, request);
				}
			});
			await this.load();
			this.#moving = this.#moving.filter((o) => o !== m);
		};
		const turn = this.#queue.then(run);
		this.#queue = turn;
		return turn;
	}

	/** Changes one part of some issues. */
	async change(issues: readonly (Parts & { id: string })[], part: Part, value: string) {
		const values: Parts = part === 'points' ? { points: value === '' ? null : Number(value) } : { [part]: value };
		if (part === 'assignee') values.assigneeName = this.members.find((m) => m.id === value)?.name ?? '';
		const list = issues.filter((i) => valueOf(i, part) !== value);
		await this.#apply(list.map((i) => ({ id: i.id, values })), (account, org, n) => {
			const i = list[n];
			return BoardService.Change(account, org, i.id, [{ part, old: valueOf(i, part), new: value }], [], []);
		});
	}

	/** Adds labels to an issue, or removes them. */
	async label(issue: { id: string; labels?: string[] | null }, add: string[], remove: string[]) {
		const labels = [...(issue.labels ?? []).filter((l) => !remove.includes(l)), ...add];
		await this.#apply([{ id: issue.id, values: { labels } }], (account, org) => BoardService.Change(account, org, issue.id, [], add, remove));
	}

	async #apply(list: Changing[], send: (account: string, org: string, n: number) => Promise<unknown>) {
		if (!list.length || !this.writable) return;
		this.#changing = [...this.#changing, ...list];
		await this.attempt(async (account, org) => {
			for (let n = 0; n < list.length; n++) await send(account, org, n);
		});
		await this.load();
		this.#changing = this.#changing.filter((c) => !list.includes(c));
	}

	/** Makes a label for an issue that has none with this name. */
	async newLabel(issue: { id: string; labels?: string[] | null }, name: string, color: string) {
		const id = await this.attempt((account, org) => BoardService.AddLabel(account, org, this.view!.board, name, color));
		if (!id) return;
		await this.load();
		await this.label(issue, [id], []);
	}

	/** Asks before issues go to the trash. */
	askDelete(issues: readonly { id: string; number?: number }[], done?: () => void) {
		const [first] = issues;
		if (!first) return;
		shell.question = {
			title: issues.length === 1 ? t('Delete {key}?', { key: issueKey(this.board, first) }) : t('Delete {count} issues?', { count: issues.length }),
			description: t('You can restore it for 30 days.'),
			action: t('Delete'),
			run: async () => {
				const place = this.place;
				if (!place) return;
				try {
					for (const i of issues) {
						await BoardService.DeleteIssue(place.account, place.org, i.id);
						this.picked.delete(i.id);
					}
					done?.();
				} finally {
					await this.load();
				}
			}
		};
	}

	askDeleteBoard() {
		const board = this.board;
		if (!board) return;
		shell.question = {
			title: t('Delete the board {name}?', { name: board.name }),
			description: t('All its issues go too, and this cannot be undone.'),
			action: t('Delete forever'),
			run: async () => {
				if (!this.place) return;
				await BoardService.Delete(this.place.account, this.place.org, board.id);
				this.settings = false;
				await this.load();
			}
		};
	}

	async export(older: boolean) {
		this.exporting = { done: 0, all: 0 };
		await this.attempt(async (account, org) => {
			const out = await BoardService.Export(account, org, this.view!.board, older);
			if (!out.folder) return;
			this.said = tn(out.issues, 'Exported {count} issue to {folder}.', 'Exported {count} issues to {folder}.', { folder: out.folder });
			if (out.missing) this.said += ` ${tn(out.missing, '{count} image is missing.', '{count} images are missing.')}`;
		});
		this.exporting = undefined;
	}

	askDropOlder() {
		shell.question = {
			title: t('Discard the older issues?'),
			description: t('They are only here, and this cannot be undone.'),
			action: t('Discard'),
			run: async () => {
				if (this.place) await BoardService.DropOlder(this.place.account, this.place.org);
				await this.load();
			}
		};
	}
}

export const boards = new Boards();
