import { SvelteSet } from 'svelte/reactivity';
import { errorText } from '#lib/domain/errors.ts';
import { keyOf, labelOf } from '#lib/domain/focus.ts';
import { mayManage } from '#lib/domain/organizations.ts';
import type { WikiHit, WikiListed, WikiOpen, WikiRevision, WikiView } from '#lib/domain/types.ts';
import { above, linkOf, step, within } from '#lib/domain/wiki.ts';
import { WikiService } from '#lib/infra/backend.ts';
import { Browser } from '#lib/infra/desktop.ts';
import { on } from '#lib/infra/events.ts';
import { organizations } from '#lib/state/organizations.svelte.ts';
import { shell } from '#lib/state/shell.svelte.ts';
import { t, tn } from '#lib/domain/i18n/index.ts';

/** How long what was typed can wait before it is kept on this computer. */
const KEEP = 800;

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

/** Something that can be done with a page, for a menu. */
export interface PageAction {
	label: string;
	run: () => unknown;
	disabled?: boolean;
	danger?: boolean;
}

/** The wiki of the organization that the window shows. The pages are on this computer, so reading needs no server. */
class Wiki {
	place = $derived(organizations.focus ?? organizations.memberships[0]);
	name = $derived(this.place ? labelOf(this.place, organizations.memberships) : '');
	/** Whether the user may remove something for good. The server decides itself. */
	manages = $derived(mayManage(this.place?.role));

	view = $state.raw<WikiView>();
	page = $state.raw<WikiOpen>();
	/** The page that the user looks at, by ID. */
	selected = $state('');
	/** The part of it to scroll to, and which click that was. */
	part = $state.raw<{ name: string }>();
	showing = $state<'page' | 'history' | 'trash'>('page');
	readonly open = new SvelteSet<string>();
	query = $state('');
	hits = $state.raw<WikiHit[]>();
	error = $state('');

	editing = $state<Editing>();
	/** What somebody else has saved meanwhile. The user has to see it before they can save. */
	theirs = $state.raw<WikiOpen>();
	saving = $state(false);
	/** Said to screen readers, and next to the buttons. */
	said = $state('');

	adding = $state.raw<{ parent: string }>();
	moving = $state('');
	importing = $state.raw<{ parent: string }>();

	pages = $derived(this.view?.pages ?? []);
	/** Whether the page on display was deleted. */
	missing = $derived(!!this.selected && !!this.view?.ready && !this.pages.some((p) => p.id === this.selected));
	/** Whether the server can be asked to change something. */
	writable = $derived(!!this.view && !this.view.old && !this.view.silent);

	#turn = 0;
	#searches = 0;
	#loading: Promise<void> = Promise.resolve();
	#timer: ReturnType<typeof setTimeout> | undefined;
	#kept: Promise<unknown> = Promise.resolve();
	#shown = '';
	/** The page that was open last in each wiki. */
	readonly #last = new Map<string, string>();

	/** Follows the wiki while it is on display. */
	connect() {
		$effect(() => {
			const key = keyOf(this.place);
			if (key !== this.#shown) this.#switch(key);
			void this.load();
		});
		const off = on('wiki', ({ data }) => {
			if (keyOf(data) === keyOf(this.place)) void this.load();
		});
		return () => {
			off();
			this.keep();
		};
	}

	#switch(key: string) {
		this.keep();
		this.#last.set(this.#shown, this.selected);
		this.#shown = key;
		this.view = this.page = this.editing = this.theirs = this.hits = this.adding = this.importing = undefined;
		this.query = this.error = this.said = this.moving = '';
		this.showing = 'page';
		this.selected = this.#last.get(key) ?? '';
		this.open.clear();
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
			const view = await WikiService.Look(place.account, place.org);
			if (turn !== this.#turn) return this.#loading;
			this.view = view;
			const id = this.selected;
			const page = view.pages?.some((p) => p.id === id) ? await WikiService.Page(place.account, place.org, id) : undefined;
			if (turn !== this.#turn) return this.#loading;
			this.page = page;
			this.error = '';
			if (this.query) void this.search(this.query);
		} catch (e) {
			if (turn === this.#turn) this.error = errorText(e);
		}
	}

	/** Runs something for the wiki on display, and shows why it has failed. */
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

	async select(id: string, part = '') {
		// What is being written is kept, so nothing has to be asked.
		this.leave();
		this.said = '';
		this.showing = 'page';
		if (id !== this.selected) this.page = undefined;
		this.selected = id;
		for (const p of above(this.pages, id)) this.open.add(p.id);
		await this.load();
		this.part = part ? { name: part } : undefined;
	}

	/** Goes where a link of a page leads. text is what the link looks like. */
	follow(address: string, text: string) {
		const to = linkOf(address);
		if (!to) return;
		if ('page' in to) return void this.select(to.page, to.part);
		if ('part' in to) return void (this.part = { name: to.part });
		// The text can say anything. Unless it has the name of the server, the user sees the address first.
		const { host, pathname } = new URL(to.url);
		const go = () => Browser.OpenURL(to.url);
		if (text.toLowerCase().includes(host || pathname.toLowerCase())) void shell.attempt(go);
		else shell.askLink(to.url, go);
	}

	async search(query: string) {
		this.query = query;
		const turn = ++this.#searches;
		if (!query.trim()) return void (this.hits = undefined);
		const hits = await this.attempt((account, org) => WikiService.Search(account, org, query));
		if (turn === this.#searches) this.hits = hits ?? [];
	}

	edit() {
		const open = this.page;
		if (!open || !this.place) return;
		const { account, org } = this.place;
		const from = open.draft ?? { tag: open.tag, base: open.page.revision, title: open.page.title, body: open.page.body };
		this.editing = { account, org, id: open.page.id, tag: from.tag, base: from.base, title: from.title, text: from.body };
		this.theirs = undefined;
		this.said = '';
		this.showing = 'page';
	}

	/** Whether what is being written differs from the page. */
	get changed() {
		const [e, p] = [this.editing, this.page?.page];
		return !!e && (e.id !== p?.id || e.title !== p.title || e.text !== p.body);
	}

	write(change: Partial<Pick<Editing, 'title' | 'text'>>) {
		if (!this.editing) return;
		Object.assign(this.editing, change);
		this.said = '';
		this.#timer ??= setTimeout(() => this.keep(), KEEP);
	}

	/** Keeps what is being written on this computer. */
	keep() {
		if (this.#timer === undefined) return this.#kept;
		clearTimeout(this.#timer);
		this.#timer = undefined;
		const e = this.editing;
		if (!e) return this.#kept;
		const draft = { page: e.id, tag: e.tag, base: e.base, title: e.title, body: e.text, time: new Date().toISOString() };
		// One after the other, so that an older text never comes last.
		this.#kept = this.#kept
			.then(() => (this.changed || this.editing !== e ? WikiService.KeepDraft(e.account, e.org, draft) : WikiService.DropDraft(e.account, e.org, e.id)))
			.catch((error) => (this.error = errorText(error)));
		return this.#kept;
	}

	/** Goes away from the editor. The text stays as a draft. */
	leave() {
		void this.keep();
		this.editing = this.theirs = undefined;
	}

	async save(close: boolean) {
		const e = this.editing;
		if (!e || this.saving) return;
		const { title, text } = e;
		this.saving = true;
		this.error = this.said = '';
		try {
			await this.keep();
			const saved = await WikiService.Save(e.account, e.org, e.id, { tag: e.tag, base: e.base, title, body: text });
			if (this.editing !== e) return void (await this.load());
			if (saved.newer) {
				this.theirs = saved.newer;
				// From here on, the user has seen it.
				e.tag = saved.newer.tag;
				e.base = saved.newer.page.revision;
				this.#timer ??= setTimeout(() => this.keep(), KEEP);
				return;
			}
			this.theirs = undefined;
			e.base = saved.revision;
			await this.load();
			// Something can have been typed meanwhile.
			if (e.title !== title || e.text !== text) this.#timer ??= setTimeout(() => this.keep(), KEEP);
			else if (close) this.editing = undefined;
			this.said = t('The page is saved.');
		} catch (error) {
			this.error = errorText(error);
		} finally {
			this.saving = false;
		}
	}

	/** Makes a new page of what is being written, for one that somebody has deleted. */
	async saveAsNew() {
		const e = this.editing;
		if (!e) return;
		await this.attempt(async (account, org) => {
			await this.keep();
			const id = await WikiService.Add(account, org, '', e.title);
			const made = await WikiService.Page(account, org, id);
			await WikiService.Save(account, org, id, { tag: made.tag, base: made.page.revision, title: e.title, body: e.text });
			await WikiService.DropDraft(account, org, e.id);
			this.editing = undefined;
			await this.select(id);
		});
	}

	discard() {
		const drop = async () => {
			clearTimeout(this.#timer);
			this.#timer = undefined;
			await this.#kept;
			const [place, id] = [this.place, this.editing?.id ?? this.selected];
			if (place) await WikiService.DropDraft(place.account, place.org, id);
			this.editing = this.theirs = undefined;
			await this.load();
		};
		if (this.editing && !this.changed && !this.page?.draft) return void this.attempt(drop);
		shell.question = { title: t('Discard your changes?'), description: t('What you have written since the page was saved is lost.'), action: t('Discard'), run: drop };
	}

	async add(parent: string, title: string) {
		const place = this.place;
		if (!place) return;
		const id = await WikiService.Add(place.account, place.org, parent, title);
		await this.select(id);
		this.edit();
	}

	move(id: string, to: { parent: string; before: string } | undefined) {
		if (!to) return;
		return this.attempt(async (account, org) => {
			await WikiService.Move(account, org, id, to);
			if (to.parent) this.open.add(to.parent);
			await this.load();
		});
	}

	askDelete(id: string) {
		const page = this.pages.find((p) => p.id === id);
		if (!page) return;
		const below = within(this.pages, id).size - 1;
		shell.question = {
			title: t('Delete the page {title}?', { title: page.title }),
			description: `${below ? `${tn(below, 'The page below it is deleted too.', 'The {count} pages below it are deleted too.')} ` : ''}${t('Everybody in the organization can restore it from the trash for 30 days.')}`,
			action: t('Delete page'),
			run: async () => {
				const place = this.place;
				if (!place) return;
				if (this.editing && within(this.pages, id).has(this.editing.id)) this.leave();
				await WikiService.Delete(place.account, place.org, id);
				if (within(this.pages, id).has(this.selected)) this.selected = page.parent;
				await this.load();
			}
		};
	}

	/** Saves what an old revision says as the newest one. */
	restore(r: WikiRevision) {
		return this.attempt(async (account, org) => {
			const open = this.page;
			if (!open) return;
			const saved = await WikiService.Save(account, org, open.page.id, { tag: open.tag, base: open.page.revision, title: r.title, body: r.body ?? '' });
			await this.load();
			if (saved.newer) return void (this.error = t('Somebody else has just saved this page. Look at the history again.'));
			this.showing = 'page';
			this.said = t('The page is saved.');
		});
	}

	export(older: boolean) {
		return this.attempt(async (account, org) => {
			const out = await WikiService.Export(account, org, older ? t('{name} wiki, older pages', { name: this.name }) : t('{name} wiki', { name: this.name }), older);
			if (out.folder) this.said = tn(out.pages, 'Exported {count} page to {folder}.', 'Exported {count} pages to {folder}.', { folder: out.folder });
		});
	}

	askDropOlder() {
		shell.question = {
			title: t('Forget the older pages?'),
			description: t('They are only on this computer, and cannot be brought back. Export them first if you are not sure.'),
			action: t('Forget them'),
			run: async () => {
				if (this.place) await WikiService.DropOlder(this.place.account, this.place.org);
			}
		};
	}

	/** What the menu of a page has. */
	actionsOf(page: Pick<WikiListed, 'id'>): PageAction[] {
		const id = page.id;
		const disabled = !this.writable;
		const up = step(this.pages, id, -1);
		const down = step(this.pages, id, 1);
		return [
			{ label: t('New page below…'), run: () => (this.adding = { parent: id }), disabled },
			{ label: t('Move up'), run: () => this.move(id, up), disabled: disabled || !up },
			{ label: t('Move down'), run: () => this.move(id, down), disabled: disabled || !down },
			{ label: t('Move to…'), run: () => (this.moving = id), disabled },
			{ label: t('Copy link'), run: () => shell.copy(`wiki:${id}`) },
			{ label: t('History'), run: () => this.select(id).then(() => (this.showing = 'history')), disabled },
			{ label: t('Import files below…'), run: () => (this.importing = { parent: id }), disabled },
			{ label: t('Delete…'), run: () => this.askDelete(id), disabled, danger: true }
		];
	}
}

export const wiki = new Wiki();
