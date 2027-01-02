<script lang="ts">
	import AllowedIcon from '@lucide/svelte/icons/shield-check';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import DeclinedIcon from '@lucide/svelte/icons/shield-ban';
	import DownIcon from '@lucide/svelte/icons/arrow-down';
	import FailedIcon from '@lucide/svelte/icons/circle-alert';
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import LoaderIcon from '@lucide/svelte/icons/loader-circle';
	import MessageIcon from '@lucide/svelte/icons/message-square-text';
	import QueuedIcon from '@lucide/svelte/icons/clock';
	import RefusedIcon from '@lucide/svelte/icons/shield-x';
	import { prefersReducedMotion } from 'svelte/motion';
	import BotAvatar from '#lib/components/bots/bot-avatar.svelte';
	import ToolGroup from '#lib/components/bots/tool-group.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import * as Bubble from '#lib/components/ui/bubble/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Marker from '#lib/components/ui/marker/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import * as MessageScroller from '#lib/components/ui/message-scroller/index.js';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import Markdown from '#lib/components/wiki/markdown.svelte';
	import { answerOf, decidedText, failureText, requestSummary, waitingMessages, whenText, type Turn } from '#lib/domain/bots.ts';
	import type { BotItem, BotView } from '#lib/domain/types.ts';
	import { linkOf } from '#lib/domain/wiki.ts';
	import { BotService } from '#lib/infra/backend.ts';
	import { Browser } from '#lib/infra/desktop.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	/** cli is the name of the AI CLI that the bot runs on. */
	let { bot, cli }: { bot: BotView; cli: string } = $props();

	const chat = $derived(bots.chat);
	const working = $derived(chat?.status === 'working');
	const waits = $derived(bots.requests.length > 0);
	const last = $derived(bots.turns.at(-1)?.id);
	const waiting = $derived(waitingMessages(bots.items));
	/** The note that the chat ends with, also if an agent has written since. */
	const lastNote = $derived.by(() => {
		const end = bots.items.findLast((i) => !i.waiting);
		return end?.kind === 'note' ? end.id : undefined;
	});

	function openLink(address: string) {
		const to = linkOf(address);
		// A bot can have read the address anywhere, and it can carry away what the bot knows.
		if (to && 'url' in to) shell.askLink(to.url, () => Browser.OpenURL(to.url));
	}

	// How long the bot works already.
	let now = $state(Date.now());
	$effect(() => {
		if (!working) return;
		now = Date.now();
		const timer = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(timer);
	});
	const seconds = $derived(chat && working ? Math.max(0, Math.floor((now - Date.parse(chat.since)) / 1000)) : 0);
	const elapsed = $derived(`${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`);

	/** How close to the end still counts as there, as in the scroller. */
	const EDGE = 8;
	let view = $state<HTMLElement | null>(null);
	const atEnd = () => !!view && view.scrollHeight - view.clientHeight - view.scrollTop <= EDGE;
	const DOWN = ['ArrowDown', 'PageDown', 'End', ' '];
	/** The scroller stops following at every gesture, and at the end there is no scrolling that would start it again. */
	function keepFollowing(e: WheelEvent | KeyboardEvent) {
		const down = e instanceof WheelEvent ? e.deltaY >= 0 : e.target === view && DOWN.includes(e.key) && !e.shiftKey;
		if (down && atEnd()) e.stopPropagation();
	}

	/** Whether the user looks at what a tool did. Then the chat must not move, or the line goes away from under the pointer. */
	let reading = $state(false);
	function read() {
		reading = true;
		// The scroller only lets go of the end for a gesture.
		view?.dispatchEvent(new WheelEvent('wheel', { deltaY: -1 }));
	}
	$effect(() => {
		void last;
		reading = false;
	});

	/** When the bot was done with a turn. */
	function ended(turn: Turn) {
		const block = turn.blocks.at(-1);
		if (!block) return '';
		if (block.kind === 'item') return block.item.at;
		const row = block.rows.at(-1)!;
		return row.kind === 'tools' ? row.items.at(-1)!.at : row.item.at;
	}
</script>

{#snippet note(item: BotItem)}
	{#if item.why === 'stopped'}
		<Marker.Root variant="separator" class="text-xs"><Marker.Content>{t('The bot was stopped here.')}</Marker.Content></Marker.Root>
	{:else if item.why === 'declined'}
		<Marker.Root class="text-xs">
			<Marker.Icon><DeclinedIcon /></Marker.Icon>
			<Marker.Content>{t('FoxTerm did not allow something that it does not know: {what}', { what: item.text ?? '' })}</Marker.Content>
		</Marker.Root>
	{:else}
		<!-- It is not read out each time that the chat is opened. -->
		<Alert.Root variant="destructive" role="group" class="border-destructive/40">
			<FailedIcon />
			<Alert.Title class="font-normal">{failureText(item.why ?? '', cli)}</Alert.Title>
			{#if item.text}<Alert.Description class="col-start-2 font-mono text-xs whitespace-pre-wrap wrap-anywhere select-text">{item.text}</Alert.Description>{/if}
			{#if item.id === lastNote && chat?.status === 'idle' && !chat.closed}
				<div class="text-foreground col-start-2 mt-2">
					{#if item.why === 'lost'}
						<Button variant="outline" size="sm" onclick={() => bots.newChat()}>{t('New chat')}</Button>
					{:else}
						<Button variant="outline" size="sm" onclick={() => bots.attempt(() => BotService.Retry(bots.chatId))}>{t('Try again')}</Button>
					{/if}
				</div>
			{/if}
		</Alert.Root>
	{/if}
{/snippet}

{#snippet heard(item: BotItem)}
	<Bubble.Root variant="outline" class="max-w-full">
		<Bubble.Content class="grid w-full min-w-0 gap-2">
			<div class="text-muted-foreground flex min-w-0 items-center gap-1.5 text-xs">
				<MessageIcon class="size-3.5 shrink-0" aria-hidden="true" />
				<span class="min-w-0 flex-1 truncate" title={formatDateTime(item.at)}>{t('Message from {session}', { session: item.from ?? '' })}</span>
				{#if item.waiting}<Badge variant="outline">{t('Not read yet')}</Badge>{/if}
			</div>
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="focus-visible:ring-ring/50 max-h-72 min-w-0 overflow-y-auto rounded-md outline-hidden select-text focus-visible:ring-3" role="region" aria-label={t('Message from {session}', { session: item.from ?? '' })} tabindex="0">
				<Markdown text={item.text ?? ''} onlink={openLink} exists={() => false} />
			</div>
		</Bubble.Content>
	</Bubble.Root>
{/snippet}

{#snippet decided(item: BotItem)}
	{#if item.request}
		{const r = $derived(item.request)}
		<Trace.Line>
			<Trace.Icon class={r.state === 'allowed' ? 'text-emerald-700 dark:text-emerald-400' : undefined}>
				{#if r.state === 'allowed'}<AllowedIcon />{:else}<RefusedIcon />{/if}
			</Trace.Icon>
			<Trace.Title title={requestSummary(r)}>{decidedText(r)}: <span class="font-mono text-xs">{requestSummary(r)}</span></Trace.Title>
		</Trace.Line>
	{/if}
{/snippet}

{#snippet answer(turn: Turn)}
	{const isLast = $derived(turn.id === last)}
	{const text = $derived(answerOf(turn))}
	{const done = $derived(!isLast || chat?.status === 'idle')}
	<Message.Root class="gap-3">
		<Message.Avatar class="min-w-7 self-start bg-transparent group-has-data-[slot=message-footer]/message:translate-y-0"><BotAvatar name={bot.name} color={bot.color} class="size-7 text-xs" /></Message.Avatar>
		<Message.Content class="gap-3 pt-1">
			{#each turn.blocks as block (block.id)}
				{#if block.kind === 'work'}
					<Trace.Root>
						{#each block.rows as row (row.id)}
							{#if row.kind === 'tools'}<ToolGroup items={row.items} {waits} onopen={read} />{:else}{@render decided(row.item)}{/if}
						{/each}
					</Trace.Root>
				{:else if block.item.kind === 'said'}
					<div class="min-w-0 select-text"><Markdown text={block.item.text ?? ''} onlink={openLink} exists={() => false} /></div>
				{:else if block.item.kind === 'heard'}
					{@render heard(block.item)}
				{:else if block.item.kind === 'note'}
					{@render note(block.item)}
				{/if}
			{/each}
			{#if isLast && waiting.length && chat?.status === 'idle' && !chat.failed && !chat.closed}
				<!-- The user has stopped the bot, or FoxTerm was closed before it could read them. -->
				<div><Button variant="outline" size="sm" onclick={() => bots.attempt(() => BotService.Retry(bots.chatId))}>{t('Let {name} read them', { name: bot.name })}</Button></div>
			{/if}
			{#if isLast && (working || chat?.status === 'queued')}
				<Marker.Root class="text-xs">
					<Marker.Icon>{#if working}<LoaderIcon class="animate-spin motion-reduce:animate-none" />{:else}<QueuedIcon />{/if}</Marker.Icon>
					<Marker.Content>
						{#if working}{t('{name} is working', { name: bot.name })} <span class="tabular-nums" aria-hidden="true">{elapsed}</span>{:else}{t('{name} waits until another bot is done', { name: bot.name })}{/if}
					</Marker.Content>
				</Marker.Root>
			{:else if isLast && chat?.busy}
				<Marker.Root class="text-xs">
					<Marker.Icon><LoaderIcon class="animate-spin motion-reduce:animate-none" /></Marker.Icon>
					<Marker.Content>{bots.asksElsewhere ? t('{name} needs your answer on {computer}', { name: bot.name, computer: chat.computer }) : t('{name} works on {computer}', { name: bot.name, computer: chat.computer })}</Marker.Content>
				</Marker.Root>
			{:else if done && text}
				<Message.Footer class={cn('-ml-1.5 gap-1 px-0', !isLast && 'opacity-0 transition-opacity group-focus-within/message:opacity-100 group-hover/message:opacity-100')}>
					<Button variant="ghost" size="icon-xs" aria-label={t('Copy the answer')} title={t('Copy the answer')} onclick={() => shell.copy(text)}><CopyIcon /></Button>
					<span class="font-normal" title={formatDateTime(ended(turn))}>{whenText(ended(turn))}</span>
				</Message.Footer>
			{/if}
		</Message.Content>
	</Message.Root>
{/snippet}

<MessageScroller.Provider autoScroll={!reading}>
	<MessageScroller.Root onwheelcapture={keepFollowing} onkeydowncapture={keepFollowing}>
		<MessageScroller.Viewport bind:ref={view} onscroll={() => atEnd() && (reading = false)} aria-label={t('Chats with {name}', { name: bot.name })} class="focus-visible:ring-ring/50 outline-hidden focus-visible:ring-3 focus-visible:ring-inset">
			<!-- The page itself says what is new, once it is complete. -->
			<MessageScroller.Content aria-live="off" class="mx-auto w-full max-w-3xl px-4 py-5">
				{#if chat?.copy}
					<Marker.Root variant="separator" class="text-xs"><Marker.Content>{t('This is a copy: you went on with the chat on another computer before this one had sent all of it.')}</Marker.Content></Marker.Root>
				{/if}
				{#each bots.turns as turn (turn.id)}
					{#if bots.moves.has(turn.id)}
						<Marker.Root variant="separator" class="text-xs"><Marker.Icon><LaptopIcon /></Marker.Icon><Marker.Content>{t('Continued on {computer}', { computer: bots.moves.get(turn.id)! })}</Marker.Content></Marker.Root>
					{/if}
					{#if turn.asked}
						<!-- A new message moves to the top, and the answer grows below it. -->
						<MessageScroller.Item messageId={`${turn.id}`} scrollAnchor>
							<Message.Root align="end">
								<Message.Content>
									<Bubble.Root align="end" variant="muted">
										<Bubble.Content class="whitespace-pre-wrap select-text [unicode-bidi:isolate]" title={turn.asked.computer ? t('{time} on {computer}', { time: formatDateTime(turn.asked.at), computer: turn.asked.computer }) : formatDateTime(turn.asked.at)}>{turn.asked.text}</Bubble.Content>
									</Bubble.Root>
								</Message.Content>
							</Message.Root>
						</MessageScroller.Item>
					{/if}
					{#if turn.blocks.length || (turn.id === last && chat && (chat.status !== 'idle' || chat.busy))}
						<MessageScroller.Item messageId={`${turn.id}-answer`}>{@render answer(turn)}</MessageScroller.Item>
					{/if}
				{/each}
			</MessageScroller.Content>
		</MessageScroller.Viewport>
		<MessageScroller.Button variant="outline" size="sm" onclick={() => (reading = false)} behavior={prefersReducedMotion.current ? 'auto' : 'smooth'} class="dark:bg-background rounded-full shadow-md"><DownIcon /> {t('Jump to latest')}</MessageScroller.Button>
	</MessageScroller.Root>
</MessageScroller.Provider>
