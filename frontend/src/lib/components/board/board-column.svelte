<script lang="ts">
	import PlusIcon from '@lucide/svelte/icons/plus';
	import IssueCard from '#lib/components/board/issue-card.svelte';
	import type { Dragged } from '#lib/components/board/issue-drag.svelte';
	import More from '#lib/components/board/more.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import type { BoardColumn, Card } from '#lib/domain/types.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	let { column, cards, drag }: { column: BoardColumn; cards: Card[]; drag: Dragged | undefined } = $props();

	/** How many cards come at once. A board with hundreds of them opens much faster this way. */
	const PAGE = 20;
	let shown = $state(PAGE);

	/** All that is in it, also what a filter hides. */
	const count = $derived(boards.filtered ? boards.all.filter((c) => c.column === column.id && c.kind !== 'epic').length : cards.length);
	const over = $derived(!!column.limit && count > column.limit);
	const here = $derived(drag?.column === column.id);
</script>

<section data-column={column.id} data-next={cards[shown]?.id} aria-label={column.name} class={cn('bg-muted/50 flex min-h-0 max-w-80 min-w-52 flex-1 flex-col rounded-lg border border-transparent', here && 'border-primary/40')}>
	<div class="flex items-center gap-2 py-1.5 pr-1.5 pl-3">
		<h3 class="truncate text-sm font-medium" title={column.name}>{column.name}</h3>
		<Badge variant={over ? 'destructive' : 'secondary'} class="tabular-nums" title={over ? t('Over the limit') : undefined}>{column.limit ? `${count} / ${column.limit}` : count}{#if over}<span class="sr-only">{t('Over the limit')}</span>{/if}</Badge>
		<Button variant="ghost" size="icon-xs" class="ml-auto" disabled={!boards.writable} aria-label={t('New issue in {column}', { column: column.name })} title={t('New issue')} onclick={() => (boards.adding = { column: column.id })}><PlusIcon /></Button>
	</div>
	<ScrollArea class="min-h-0 flex-1">
		<ul class="grid grid-cols-1 gap-2 px-2 pt-1.5 pb-3">
			{#each cards.slice(0, shown) as card (card.id)}
				<IssueCard {card} dragged={!!drag?.ids.includes(card.id)} target={here && drag?.before === card.id} />
			{/each}
			{#if here && !drag?.before}<li class="bg-primary pointer-events-none h-0.5 rounded-full" aria-hidden="true"></li>{/if}
		</ul>
		{#if shown < cards.length}{#key shown}<More onmore={() => (shown += PAGE)} />{/key}{/if}
	</ScrollArea>
</section>
