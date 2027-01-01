<script lang="ts">
	import BackIcon from '@lucide/svelte/icons/arrow-left';
	import ChatsIcon from '@lucide/svelte/icons/messages-square';
	import DownIcon from '@lucide/svelte/icons/arrow-down';
	import MoreIcon from '@lucide/svelte/icons/ellipsis';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import ApprovalCard from '#lib/components/bots/approval-card.svelte';
	import BotAvatar from '#lib/components/bots/bot-avatar.svelte';
	import Composer from '#lib/components/bots/composer.svelte';
	import ToolGroup from '#lib/components/bots/tool-group.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import Markdown from '#lib/components/wiki/markdown.svelte';
	import { decidedText, failureText, modes, requestSummary, stateText } from '#lib/domain/bots.ts';
	import type { BotItem, BotView } from '#lib/domain/types.ts';
	import { linkOf } from '#lib/domain/wiki.ts';
	import { BotService, Kind } from '#lib/infra/backend.ts';
	import { Browser } from '#lib/infra/desktop.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { agents } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	/** narrow means that the list of bots has no room next to the chat. */
	let { bot, narrow }: { bot: BotView; narrow: boolean } = $props();

	const chat = $derived(bots.chat);
	const cli = $derived(agents[bot.kind as Kind]?.label ?? '');
	const mode = $derived(modes(bot.kind).find((m) => m.value === bot.mode)?.short ?? '');
	const request = $derived(bots.requests[0]);
	const placeOf = (id: string) => (id ? (projects.local.find((p) => p.id === id)?.name ?? t('A project that is gone')) : t('No project'));

	let list = $state<HTMLElement>();
	let content = $state<HTMLElement>();
	let chatsOpen = $state(false);
	/** Whether the user is at the end, and wants to stay there. */
	let following = $state(true);

	const atEnd = () => !list || list.scrollTop + list.clientHeight > list.scrollHeight - 48;
	let top = 0;
	/** Only the user scrolls up. The end also moves away by itself, when there is more to read or less room. */
	function scrolled() {
		if (!list) return;
		if (atEnd()) following = true;
		else if (list.scrollTop < top) following = false;
		top = list.scrollTop;
	}
	const toEnd = () => list?.scrollTo({ top: list.scrollHeight });

	// Another chat begins at its end.
	$effect(() => {
		void bots.chatId;
		following = true;
	});
	// The content also grows without a new item, such as when code gets its colors.
	$effect(() => {
		if (!list || !content) return;
		const size = new ResizeObserver(() => {
			if (following) toEnd();
		});
		size.observe(content);
		size.observe(list);
		return () => size.disconnect();
	});

	function openLink(address: string) {
		const to = linkOf(address);
		// A bot can have read the address anywhere, and it can carry away what the bot knows.
		if (to && 'url' in to) shell.askLink(to.url, () => Browser.OpenURL(to.url));
	}

	// How long the bot works already.
	let now = $state(Date.now());
	const working = $derived(chat?.status === 'working');
	$effect(() => {
		if (!working) return;
		now = Date.now();
		const timer = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(timer);
	});
	const seconds = $derived(chat && working ? Math.max(0, Math.floor((now - Date.parse(chat.since)) / 1000)) : 0);
	const elapsed = $derived(`${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`);

	/** Whether this is the first that the bot does for a message. */
	const begins = (n: number) => {
		const before = bots.rows[n - 1];
		return !before || (before.kind === 'item' && before.item.kind === 'asked');
	};
	const lastNote = $derived(bots.items.at(-1)?.kind === 'note' ? bots.items.at(-1)?.id : undefined);
</script>

{#snippet note(item: BotItem)}
	{#if item.why === 'stopped'}
		<p class="text-muted-foreground text-xs">{t('The bot was stopped here.')}</p>
	{:else if item.why === 'declined'}
		<p class="text-muted-foreground text-xs wrap-anywhere">{t('FoxTerm did not allow something that it does not know: {what}', { what: item.text ?? '' })}</p>
	{:else}
		<div class="border-destructive/40 bg-destructive/5 grid gap-2 rounded-lg border px-3 py-2 text-sm" role="group">
			<p>{failureText(item.why ?? '', cli)}</p>
			{#if item.text}<p class="text-muted-foreground font-mono text-xs whitespace-pre-wrap wrap-anywhere select-text">{item.text}</p>{/if}
			{#if item.id === lastNote && chat?.status === 'idle' && !chat.closed}
				<div class="flex gap-2">
					{#if item.why === 'lost'}
						<Button variant="outline" size="sm" onclick={() => bots.newChat()}>{t('New chat')}</Button>
					{:else}
						<Button variant="outline" size="sm" onclick={() => bots.attempt(() => BotService.Retry(bots.chatId))}>{t('Try again')}</Button>
					{/if}
				</div>
			{/if}
		</div>
	{/if}
{/snippet}

<div class="flex h-full min-w-0 flex-col">
	<div class="flex h-12 shrink-0 items-center gap-2 border-b pr-2 pl-3">
		{#if narrow}
			<Button variant="ghost" size="icon-sm" class="-ml-1" aria-label={t('Back to the bots')} title={t('Back to the bots')} onclick={() => (bots.inChat = false)}><BackIcon /></Button>
		{/if}
		<BotAvatar name={bot.name} color={bot.color} class="size-7 text-xs" />
		<div class="min-w-0 flex-1">
			<h3 class="truncate text-sm leading-tight font-medium">{bot.name}</h3>
			<p class="text-muted-foreground truncate text-xs leading-tight">{cli} · {mode}</p>
		</div>
		<Button variant="outline" size="sm" disabled={!bots.chatId} onclick={() => bots.newChat()}><PlusIcon /> <span class={cn(narrow && 'sr-only')}>{t('New chat')}</span></Button>
		<Popover.Root bind:open={chatsOpen}>
			<Popover.Trigger>
				{#snippet child({ props })}
					<Button {...props} variant="outline" size="sm" disabled={!bot.chats?.length}><ChatsIcon /> <span class={cn(narrow && 'sr-only')}>{t('Chats')}</span></Button>
				{/snippet}
			</Popover.Trigger>
			<Popover.Content align="end" class="w-80 p-1">
				<ul class="max-h-80 overflow-y-auto" aria-label={t('Chats with {name}', { name: bot.name })}>
					{#each bot.chats ?? [] as c (c.id)}
						<li class="hover:bg-muted flex items-center rounded-md pr-1">
							<button
								type="button"
								class="focus-visible:ring-ring min-w-0 flex-1 rounded-md px-2 py-1.5 text-left outline-hidden focus-visible:ring-2"
								aria-current={c.id === bots.chatId || undefined}
								onclick={() => {
									chatsOpen = false;
									void bots.select(bot, c.id);
								}}
							>
								<span class={cn('block truncate text-sm', (c.id === bots.chatId || c.unread) && 'font-medium')}>{c.title}</span>
								<span class={cn('block truncate text-xs', c.status === 'asking' ? 'text-amber-700 dark:text-amber-400' : 'text-muted-foreground')}>{placeOf(c.projectId)} · {stateText(c.status, c)}</span>
							</button>
							<Button
								variant="ghost"
								size="icon-xs"
								aria-label={t('Delete chat {title}', { title: c.title })}
								title={t('Delete chat')}
								onclick={() => {
									chatsOpen = false;
									bots.askDeleteChat(c.id, c.title);
								}}><TrashIcon /></Button
							>
						</li>
					{/each}
				</ul>
			</Popover.Content>
		</Popover.Root>
		<DropdownMenu.Root>
			<DropdownMenu.Trigger>
				{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label={t('More for {name}', { name: bot.name })} title={t('More')}><MoreIcon /></Button>{/snippet}
			</DropdownMenu.Trigger>
			<DropdownMenu.Content align="end" class="min-w-40">
				<DropdownMenu.Item onSelect={() => (bots.form = { bot })}>{t('Edit bot…')}</DropdownMenu.Item>
				<DropdownMenu.Separator />
				<DropdownMenu.Item disabled={!chat} onSelect={() => chat && bots.askDeleteChat(chat.id, chat.title)}>{t('Delete chat…')}</DropdownMenu.Item>
				<DropdownMenu.Item variant="destructive" onSelect={() => bots.askDelete(bot)}>{t('Delete bot…')}</DropdownMenu.Item>
			</DropdownMenu.Content>
		</DropdownMenu.Root>
	</div>

	<div class="relative min-h-0 flex-1">
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div bind:this={list} class="h-full overflow-y-auto outline-hidden" role="region" aria-label={t('Chats with {name}', { name: bot.name })} tabindex="0" onscroll={scrolled}>
			<div bind:this={content} class="mx-auto flex min-h-full w-full max-w-3xl flex-col gap-4 px-4 py-5">
				{#if !bots.chatId}
					<div class="m-auto grid max-w-sm justify-items-center gap-3 text-center">
						<BotAvatar name={bot.name} color={bot.color} class="size-12 text-lg" />
						<p class="text-base font-medium">{t('What should {name} do?', { name: bot.name })}</p>
						<p class="text-muted-foreground line-clamp-4 text-sm wrap-anywhere">{bot.role || t('Write a message below. You can send more when it has answered.')}</p>
					</div>
				{/if}
				{#each bots.rows as row, n (row.id)}
					{#if row.kind === 'item' && row.item.kind === 'asked'}
						<div class="bg-muted ml-auto max-w-[85%] rounded-2xl rounded-br-md px-3.5 py-2 text-sm whitespace-pre-wrap wrap-anywhere select-text [unicode-bidi:isolate]" title={formatDateTime(row.item.at)}>{row.item.text}</div>
					{:else}
						<!-- What the user has decided belongs to the tool above it. -->
						<div class={cn('flex min-w-0 gap-3', row.kind === 'item' && row.item.kind === 'permission' && !begins(n) && '-mt-2.5')}>
							<div class="w-7 shrink-0">{#if begins(n)}<BotAvatar name={bot.name} color={bot.color} class="size-7 text-xs" />{/if}</div>
							<div class="min-w-0 flex-1 self-center">
								{#if row.kind === 'tools'}
									<ToolGroup items={row.items} waits={!!request} />
								{:else if row.item.kind === 'said'}
									<div title={formatDateTime(row.item.at)}><Markdown text={row.item.text ?? ''} onlink={openLink} exists={() => false} /></div>
								{:else if row.item.kind === 'permission' && row.item.request}
									{const r = $derived(row.item.request)}
									<p class="text-muted-foreground min-w-0 truncate text-xs" title={requestSummary(r)}>
										<span class={cn('font-medium', r.state === 'allowed' && 'text-emerald-700 dark:text-emerald-400')}>{decidedText(r)}:</span> <span class="font-mono">{requestSummary(r)}</span>
									</p>
								{:else if row.item.kind === 'note'}
									{@render note(row.item)}
								{/if}
							</div>
						</div>
					{/if}
				{/each}
				{#if chat?.status === 'working' || chat?.status === 'queued'}
					<div class="text-muted-foreground flex items-center gap-3 text-xs">
						<span class="flex w-7 justify-center gap-0.5" aria-hidden="true">
							{#each [0, 1, 2] as dot (dot)}<span class={cn('bg-muted-foreground size-1 rounded-full', working && 'animate-pulse motion-reduce:animate-none')} style:animation-delay="{dot * 200}ms"></span>{/each}
						</span>
						{#if working}{t('{name} is working', { name: bot.name })}<span class="tabular-nums" aria-hidden="true">{elapsed}</span>{:else}{t('{name} waits until another bot is done', { name: bot.name })}{/if}
					</div>
				{/if}
			</div>
		</div>
		{#if !following}
			<Button
				variant="outline"
				size="sm"
				class="bg-background dark:bg-background absolute bottom-3 left-1/2 -translate-x-1/2 rounded-full shadow-md"
				onclick={() => {
					following = true;
					toEnd();
				}}><DownIcon /> {t('Jump to latest')}</Button
			>
		{/if}
	</div>

	<div class="mx-auto grid w-full max-w-3xl shrink-0 gap-2 px-4 pt-1 pb-4">
		{#if bots.error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{bots.error}</p>{/if}
		{#if request?.request}
			{#key request.id}<ApprovalCard item={request} request={request.request} name={bot.name} count={bots.requests.length} onleave={() => document.querySelector<HTMLElement>('[data-bot-message]')?.focus()} />{/key}
		{/if}
		<div><Composer {bot} /></div>
	</div>
</div>
