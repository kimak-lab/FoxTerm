<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import LoaderIcon from '@lucide/svelte/icons/loader-circle';
	import Changes from '#lib/components/bots/changes.svelte';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import { SvelteSet } from 'svelte/reactivity';
	import { doingText, toolDetail, toolState, toolsText } from '#lib/domain/bots.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { BotItem, BotTool } from '#lib/domain/types.ts';
	import { BotService } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	/** waits means that the bot needs an answer before it goes on, so nothing runs. */
	let { items, waits }: { items: readonly BotItem[]; waits: boolean } = $props();

	const tools = $derived(items.map((i) => i.tool).filter((x): x is BotTool => !!x));
	const running = $derived(tools.findLast((x) => x.state === 'running'));
	const failed = $derived(tools.some((x) => x.state === 'failed'));
	let open = $state(false);
	/** The tools whose details the user looks at. What is closed is not made, because it would fetch the output of each. */
	const opened = new SvelteSet<number>();
</script>

{#snippet head(text: string, isOpen: boolean, mono: boolean)}
	<ChevronIcon class={cn('size-3.5 shrink-0 transition-transform', isOpen && 'rotate-90')} />
	<span class={cn('min-w-0 truncate', mono && 'font-mono')}>{text}</span>
{/snippet}

<Collapsible.Root bind:open class="min-w-0 text-xs">
	<Collapsible.Trigger class="text-muted-foreground hover:text-foreground focus-visible:ring-ring flex max-w-full items-center gap-1.5 rounded-sm py-0.5 outline-hidden focus-visible:ring-2">
		{@render head(running ? (waits ? t('Waits for your answer: {what}', { what: toolDetail(running) }) : doingText(running)) : toolsText(tools), open, false)}
		{#if running && waits}<!-- The card says the rest. -->{:else if running}<LoaderIcon class="size-3 shrink-0 animate-spin motion-reduce:animate-none" />{:else if failed}<span class="text-destructive shrink-0">{t('Failed|tool')}</span>{/if}
	</Collapsible.Trigger>
	<Collapsible.Content>
		{#if open}
			<ul class="mt-1 ml-1.5 grid min-w-0 gap-1 border-l pl-3">
				{#each items as item (item.id)}
					{#if item.tool}{@render one(item, item.tool)}{/if}
				{/each}
			</ul>
		{/if}
	</Collapsible.Content>
</Collapsible.Root>

{#snippet one(item: BotItem, tool: BotTool)}
	{const state = $derived(waits && tool.state === 'running' ? '' : toolState(tool))}
	<li class="min-w-0">
		{#if tool.hasOutput || tool.changes?.length}
			<Collapsible.Root class="min-w-0" bind:open={() => opened.has(item.id), (now) => void (now ? opened.add(item.id) : opened.delete(item.id))}>
				<Collapsible.Trigger class="group/head text-muted-foreground hover:text-foreground focus-visible:ring-ring flex max-w-full items-center gap-1.5 rounded-sm py-0.5 outline-hidden focus-visible:ring-2">
					<ChevronIcon class="size-3.5 shrink-0 transition-transform group-data-[state=open]/head:rotate-90" />
					<span class="min-w-0 truncate font-mono" title={toolDetail(tool)}>{toolDetail(tool)}</span>
					{#if state}<span class={cn('shrink-0', tool.state === 'failed' && 'text-destructive')}>{state}</span>{/if}
				</Collapsible.Trigger>
				<Collapsible.Content class="grid min-w-0 gap-2 py-1 pl-5">
					{#if opened.has(item.id) && tool.changes?.length}<Changes changes={tool.changes} />{/if}
					{#if opened.has(item.id) && tool.hasOutput}
						{#await BotService.Output(bots.chatId, item.id)}
							<p class="text-muted-foreground" role="status">{t('Loading…')}</p>
						{:then output}
							<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
							<pre class="bg-muted/60 max-h-72 overflow-auto rounded-md border p-2 font-mono whitespace-pre-wrap wrap-anywhere select-text" role="region" aria-label={t('Output of the tool')} tabindex="0">{output}</pre>
							{#if tool.cut}<p class="text-muted-foreground">{t('Only the beginning is kept.')}</p>{/if}
						{:catch e}
							<p class="text-destructive wrap-anywhere" role="alert">{errorText(e)}</p>
						{/await}
					{/if}
				</Collapsible.Content>
			</Collapsible.Root>
		{:else}
			<p class="text-muted-foreground flex min-w-0 items-center gap-1.5 py-0.5 pl-5">
				<span class="min-w-0 truncate font-mono" title={toolDetail(tool)}>{toolDetail(tool)}</span>
				{#if state}<span class={cn('shrink-0', tool.state === 'failed' && 'text-destructive')}>{state}</span>{/if}
			</p>
		{/if}
	</li>
{/snippet}
