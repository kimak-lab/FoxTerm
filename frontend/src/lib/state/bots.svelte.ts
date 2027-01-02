import { SvelteMap } from 'svelte/reactivity';
import { chatToOpen, firstPlace, merged, movesOf, openRequests, requestSummary, requestTitle, sortBots, turnsOf } from '#lib/domain/bots.ts';
import { errorText } from '#lib/domain/errors.ts';
import type { BotUpdate } from '#lib/domain/events.ts';
import type { BotItem, BotOverview, BotProfile, BotView } from '#lib/domain/types.ts';
import { BotService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';
import { hostOf } from '#lib/domain/organizations.ts';
import { organizations } from '#lib/state/organizations.svelte.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import { shell } from '#lib/state/shell.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** The bots of the user, and the chat with one of them that the window shows. */
class Bots {
	#overview = $state.raw<BotOverview>();
	/** Whether the list has come, so that an empty one means that there are no bots. */
	loaded = $state(false);
	list = $derived(sortBots(this.#overview?.bots ?? []));
	/** The ones that cannot go on without the user. */
	asking = $derived(this.list.filter((b) => b.status === 'asking'));

	/** How the bots get to the other computers of the user. */
	sync = $derived(this.#overview?.sync);
	/** The servers that can have them. */
	servers = $derived(organizations.accounts.filter((a) => !a.signedOut));
	/** The name of the one that has them. */
	server = $derived(hostOf(organizations.accounts.find((a) => a.id === this.sync?.account)?.address ?? '') || t('The server'));
	/** Whether the user has to decide about it. */
	mayAsk = $derived(!!this.sync && !this.sync.asked && this.servers.length > 0);
	syncError = $state('');

	#selected = $state('');
	bot = $derived(this.list.find((b) => b.id === this.#selected));
	/** The chat on display, or empty for a new one. */
	chatId = $state('');
	chat = $derived(this.bot?.chats?.find((c) => c.id === this.chatId));
	items = $state.raw<BotItem[]>([]);
	turns = $derived(turnsOf(this.items));
	moves = $derived(movesOf(this.turns));
	/** What the bot needs permission for, the first one first. */
	requests = $derived(this.chat?.computer ? [] : openRequests(this.items));
	/** Whether the bot waits for the user on another computer. */
	asksElsewhere = $derived(!!this.chat?.computer && openRequests(this.items).length > 0);
	loading = $state(false);
	error = $state('');
	/** Set while the user makes a bot, or changes one. */
	form = $state.raw<{ bot?: BotView; start?: Partial<BotProfile> }>();
	/** Said to screen readers: what is done, not each piece of it. */
	announcement = $state('');
	/** Whether the user sees the chat, not only the list, in a narrow window. */
	inChat = $state(false);
	/** Whether the chat itself is on the screen. */
	visible = $state(false);

	readonly #drafts = new SvelteMap<string, string>();
	/** The project that a new chat with each bot works in, where the user has chosen one. */
	readonly #places = new SvelteMap<string, string>();
	#seq = 0;
	#turn = 0;
	/** What came while the chat was being opened. */
	#early: BotUpdate[] = [];

	connect() {
		let fresh = false;
		const offs = [
			on('bots', ({ data }) => {
				fresh = true;
				this.#follow(data);
			}),
			on('bot-chat', ({ data }) => this.#more(data))
		];
		void BotService.Overview().then((overview) => {
			if (!fresh) this.#follow(overview);
		});
		return () => {
			for (const off of offs) off();
		};
	}

	/** Shows a chat as long as the page is there. */
	show() {
		const bot = this.bot ?? this.list[0];
		if (bot) void this.select(bot, this.bot ? this.chatId || undefined : undefined);
		return () => {
			this.#turn++;
			this.#early = [];
			void BotService.Open('').catch(() => {});
		};
	}

	#follow(next: BotOverview) {
		const before = this.chat;
		this.#overview = next;
		this.loaded = true;
		const now = this.chat;
		const name = this.bot?.name ?? '';
		if (this.chatId && !now && this.bot && before) {
			// It was deleted.
			this.newChat();
		} else if (before && now && before.status !== now.status) {
			if (now.status === 'asking' && now.request) this.announcement = `${requestTitle(name, now.request)}: ${requestSummary(now.request)}`;
			else if (now.status === 'idle') this.announcement = now.failed ? t('{name} has failed', { name }) : t('{name} has answered: {text}', { name, text: now.preview });
		}
	}

	#more(u: BotUpdate) {
		if (u.chat !== this.chatId) return;
		if (this.loading) {
			this.#early.push(u);
			return;
		}
		if (u.seq <= this.#seq) return;
		if (u.seq !== this.#seq + 1) {
			void this.#load();
			return;
		}
		this.#seq = u.seq;
		this.items = merged(this.items, u.items ?? []);
	}

	async #load() {
		const turn = ++this.#turn;
		const id = this.chatId;
		this.loading = true;
		this.#early = [];
		try {
			const page = await BotService.Open(id);
			if (turn !== this.#turn) return;
			this.items = page.items ?? [];
			this.#seq = page.seq;
		} catch (e) {
			if (turn !== this.#turn) return;
			this.items = [];
			this.error = errorText(e);
		}
		this.loading = false;
		const early = this.#early;
		this.#early = [];
		for (const u of early) this.#more(u);
	}

	/** Shows a bot with the chat that waits for the user, or else with the last one. */
	select(bot: BotView, chatId = chatToOpen(bot)?.id ?? '') {
		const same = this.#selected === bot.id && this.chatId === chatId;
		this.#selected = bot.id;
		this.chatId = chatId;
		this.error = '';
		this.inChat = true;
		if (!same) this.items = [];
		return this.#load();
	}

	newChat() {
		if (this.bot) void this.select(this.bot, '');
	}

	/** Brings a chat up from anywhere, such as from a notification. Without it, the page shows what waits for the user. */
	reveal(chatId?: string) {
		const bot = chatId === undefined ? this.asking[0] : this.list.find((b) => b.chats?.some((c) => c.id === chatId));
		shell.botsOpen = true;
		if (bot) void this.select(bot, chatId);
	}

	get #draftKey() {
		return this.chatId || `new ${this.#selected}`;
	}

	get draft() {
		return this.#drafts.get(this.#draftKey) ?? '';
	}

	set draft(text: string) {
		this.#drafts.set(this.#draftKey, text);
	}

	/** The project that the chat works in, or empty for none. */
	get place() {
		return this.chat?.projectId ?? this.#places.get(this.#selected) ?? firstPlace(projects.local, projects.project);
	}

	set place(id: string) {
		this.#places.set(this.#selected, id);
	}

	project = $derived(projects.local.find((p) => p.id === this.place));
	/** The folder that the user has to trust first. */
	untrusted = $derived(this.project && !this.chat?.closed && !(this.#overview?.trusted ?? []).includes(this.project.id) ? this.project : undefined);

	/** Lets a server have the bots, or none with an empty account. */
	async setSync(account: string) {
		this.syncError = '';
		try {
			await BotService.Sync(account);
			this.#follow(await BotService.Overview());
		} catch (e) {
			this.syncError = errorText(e);
		}
	}

	/** What the user should know before something is deleted that the server has too. */
	#everywhere(text: string) {
		return this.sync?.on ? `${text} ${t('This also deletes it on the server and on your other computers. A backup of the server can still have it.')}` : text;
	}

	/** Runs something, and shows why it has failed. */
	async attempt<T>(action: () => Promise<T>): Promise<T | undefined> {
		this.error = '';
		try {
			return await action();
		} catch (e) {
			this.error = errorText(e);
		}
	}

	/** Sends what the user has written. It stays there if that fails. */
	async send() {
		const bot = this.bot;
		const key = this.#draftKey;
		const text = this.draft;
		if (!bot || !text.trim()) return;
		const chatId = this.chatId;
		const id = await this.attempt(() => BotService.Send({ botId: bot.id, chatId, projectId: chatId ? '' : this.place, text }));
		if (!id) return;
		// Not what was typed since then.
		if (this.#drafts.get(key) === text) this.#drafts.delete(key);
		if (!chatId && this.#selected === bot.id && !this.chatId) await this.select(bot, id);
	}

	askDeleteChat(id: string, title: string) {
		shell.question = {
			title: t('Delete this chat?'),
			description: this.#everywhere(t('FoxTerm forgets what was said in it. Files that the bot has changed stay as they are.')),
			details: [{ label: t('Chats'), names: [title], count: 1 }],
			action: t('Delete chat'),
			run: async () => {
				await BotService.DeleteChat(id);
				if (this.chatId === id) this.newChat();
			}
		};
	}

	askDelete(bot: BotView) {
		shell.question = {
			title: t('Delete bot {name}?', { name: bot.name }),
			description: this.#everywhere(t('Its role and all its chats are deleted. Files that it has changed stay as they are.')),
			action: t('Delete bot'),
			run: async () => {
				await BotService.Delete(bot.id);
				if (this.#selected !== bot.id) return;
				this.#selected = this.chatId = '';
				this.items = [];
				this.inChat = false;
			}
		};
	}

	/** Saves the form. */
	async save(profile: BotProfile, bot?: BotView) {
		if (bot) {
			await BotService.Edit(bot.id, profile);
			return;
		}
		const id = await BotService.Create(profile);
		// The list may not have it yet.
		this.#follow(await BotService.Overview());
		const made = this.list.find((b) => b.id === id);
		if (made) void this.select(made, '');
	}
}

export const bots = new Bots();
