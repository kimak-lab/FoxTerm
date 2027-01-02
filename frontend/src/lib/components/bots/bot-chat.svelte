<script lang="ts">
	import BackIcon from '@lucide/svelte/icons/arrow-left';
	import ChatsIcon from '@lucide/svelte/icons/messages-square';
	import MoreIcon from '@lucide/svelte/icons/ellipsis';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import ApprovalCard from '#lib/components/bots/approval-card.svelte';
	import BotAvatar from '#lib/components/bots/bot-avatar.svelte';
	import Composer from '#lib/components/bots/composer.svelte';
	import Transcript from '#lib/components/bots/transcript.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { modes, stateText } from '#lib/domain/bots.ts';
	import type { BotChat as Chat, BotView } from '#lib/domain/types.ts';
	import { Kind } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { agents } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	/** narrow means that the list of bots has no room next to the chat. */
	let { bot, narrow }: { bot: BotView; narrow: boolean } = $props();

	const chat = $derived(bots.chat);
	const cli = $derived(agents[bot.kind as Kind]?.label ?? '');
	const mode = $derived(modes(bot.kind).find((m) => m.value === bot.mode)?.short ?? '');
	const request = $derived(bots.requests[0]);
	const placeOf = (c: Chat) => projects.local.find((p) => p.id === c.projectId)?.name ?? (c.project || (c.projectId ? t('A project that is gone') : t('No project')));

	let chatsOpen = $state(false);
</script>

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
								<span class={cn('block truncate text-sm', (c.id === bots.chatId || c.unread) && 'font-medium')}>{c.title}{#if c.copy}<span class="text-muted-foreground font-normal">{` (${t('copy')})`}</span>{/if}</span>
								<span class={cn('block truncate text-xs', c.status === 'asking' ? 'text-amber-700 dark:text-amber-400' : 'text-muted-foreground')}>{[placeOf(c), c.computer, stateText(c.status, c)].filter(Boolean).join(' · ')}</span>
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

	<div class="min-h-0 flex-1">
		{#if bots.chatId}
			<!-- Another chat begins at its end. -->
			{#key bots.chatId}<Transcript {bot} {cli} />{/key}
		{:else}
			<Empty.Root class="h-full overflow-y-auto">
				<Empty.Header>
					<Empty.Media><BotAvatar name={bot.name} color={bot.color} class="size-12 text-lg" /></Empty.Media>
					<Empty.Title>{t('What should {name} do?', { name: bot.name })}</Empty.Title>
					<Empty.Description class="line-clamp-4 wrap-anywhere">{bot.role || t('Write a message below. You can send more when it has answered.')}</Empty.Description>
				</Empty.Header>
			</Empty.Root>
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
