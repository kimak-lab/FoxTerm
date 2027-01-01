<script lang="ts">
	import ShieldIcon from '@lucide/svelte/icons/shield-question-mark';
	import Changes from '#lib/components/bots/changes.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { requestTitle } from '#lib/domain/bots.ts';
	import type { BotItem, BotRequest } from '#lib/domain/types.ts';
	import { BotService } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		item: BotItem;
		request: BotRequest;
		name: string;
		/** How many wait, this one included. */
		count: number;
		/** The card goes away, and had the focus. */
		onleave: () => void;
	}

	let { item, request: r, name, count, onleave }: Props = $props();

	/** How long the buttons do nothing at first. The card comes up by itself, maybe under a pointer that is about to click. */
	const WAIT = 500;

	const uid = $props.id();
	let ready = $state(false);
	let busy = $state(false);
	let box = $state<HTMLElement | null>(null);
	let card = $state<HTMLElement | null>(null);
	let more = $state(false);

	$effect(() => {
		const timer = setTimeout(() => (ready = true), WAIT);
		return () => clearTimeout(timer);
	});

	const look = () => (more = !!box && box.scrollTop + box.clientHeight < box.scrollHeight - 4);
	$effect(() => {
		if (!box) return;
		const size = new ResizeObserver(look);
		size.observe(box);
		look();
		return () => size.disconnect();
	});

	async function answer(allow: boolean) {
		if (!ready || busy) return;
		// A button that is disabled loses the focus.
		const focused = !!card?.contains(document.activeElement);
		busy = true;
		await bots.attempt(() => BotService.Answer(bots.chatId, item.id, allow));
		busy = false;
		if (focused) onleave();
	}
</script>

<!-- It takes no focus, so that what the user types next does not answer it. -->
<div bind:this={card} class="bg-card grid min-w-0 gap-2 rounded-lg border border-amber-500/60 p-3 shadow-sm" role="group" aria-labelledby="{uid}-title">
	<div class="flex items-center gap-2">
		<ShieldIcon class="size-4 shrink-0 text-amber-600 dark:text-amber-400" />
		<h4 id="{uid}-title" class="min-w-0 flex-1 text-sm font-medium wrap-anywhere">{requestTitle(name, r)}</h4>
		{#if count > 1}<span class="text-muted-foreground shrink-0 text-xs tabular-nums">{t('{number} of {count}', { number: 1, count })}</span>{/if}
	</div>
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div bind:this={box} onscroll={look} class="grid max-h-[35vh] min-w-0 gap-2 overflow-y-auto" role="region" aria-label={t('What it asks for')} tabindex="0">
		{#if r.text}<pre class="bg-muted/60 rounded-md px-2.5 py-2 font-mono text-xs whitespace-pre-wrap wrap-anywhere select-text">{r.text}</pre>{/if}
		{#if r.changes?.length}<Changes changes={r.changes} />{/if}
		{#if r.reason}<p class="text-muted-foreground text-xs wrap-anywhere select-text">{t('The bot says: {reason}', { reason: r.reason })}</p>{/if}
		{#if !r.complete}<p class="text-destructive text-xs">{t('FoxTerm does not know what this is about, so you can only deny it.')}</p>{/if}
	</div>
	<div class="flex flex-wrap items-center gap-2">
		<p class="text-muted-foreground min-w-0 flex-1 truncate text-xs" title={r.folder}>
			{#if more}<span class="font-medium text-amber-700 dark:text-amber-400">{t('Scroll to see all of it.')}</span>{:else if r.folder}{t('In {folder}', { folder: r.folder })}{/if}
		</p>
		<Button variant="outline" size="sm" disabled={!ready || busy} onclick={() => answer(false)}>{t('Deny')}</Button>
		<Button size="sm" disabled={!ready || busy || !r.complete} onclick={() => answer(true)}>{t('Allow once')}</Button>
	</div>
</div>
