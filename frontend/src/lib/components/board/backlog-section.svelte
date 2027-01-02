<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import BacklogRow from '#lib/components/board/backlog-row.svelte';
	import type { Dragged } from '#lib/components/board/issue-drag.svelte';
	import More from '#lib/components/board/more.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import type { BoardColumn, Card } from '#lib/domain/types.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let { column, cards, drag }: { column: BoardColumn; cards: Card[]; drag: Dragged | undefined } = $props();

	const PAGE = 50;
	let shown = $state(PAGE);
	let open = $state(true);

	const points = $derived(cards.reduce((sum, c) => sum + (c.points ?? 0), 0));
	const picked = $derived(cards.filter((c) => boards.picked.has(c.id)).length);
	const here = $derived(drag?.column === column.id);

	function pick(all: boolean) {
		for (const c of cards) if (all) boards.picked.add(c.id);
			else boards.picked.delete(c.id);
	}
</script>

<Collapsible.Root bind:open>
	<section data-column={column.id} data-next={open ? cards[shown]?.id : undefined} aria-label={column.name} class={cn('rounded-lg border', here && 'border-primary/60')}>
		<div class="bg-muted/50 flex items-center gap-2 rounded-t-lg px-2 py-1">
			<Checkbox checked={!!cards.length && picked === cards.length} indeterminate={picked > 0 && picked < cards.length} disabled={!cards.length || !boards.writable} aria-label={t('Select all in {column}', { column: column.name })} onCheckedChange={(on) => pick(!!on)} />
			<Collapsible.Trigger>
				{#snippet child({ props })}
					<Button {...props} variant="ghost" size="sm" class="min-w-0"><ChevronIcon class={cn('transition-transform motion-reduce:transition-none', open && 'rotate-90')} /><span class="truncate">{column.name}</span></Button>
				{/snippet}
			</Collapsible.Trigger>
			<Badge variant="secondary" class="tabular-nums">{cards.length}</Badge>
			{#if points}<span class="text-muted-foreground text-xs">{tn(points, '{count} point', '{count} points')}</span>{/if}
			<Button variant="ghost" size="icon-xs" class="ml-auto" disabled={!boards.writable} aria-label={t('New issue in {column}', { column: column.name })} title={t('New issue')} onclick={() => (boards.adding = { column: column.id })}><PlusIcon /></Button>
		</div>
		<Collapsible.Content class="overflow-hidden rounded-b-lg">
			{#if cards.length}
				<Table.Root class="table-fixed" aria-label={column.name}>
					<Table.Body>
						{#each cards.slice(0, shown) as card (card.id)}
							<BacklogRow {card} dragged={!!drag?.ids.includes(card.id)} target={here && drag?.before === card.id} />
						{/each}
					</Table.Body>
				</Table.Root>
				{#if shown < cards.length}{#key shown}<More onmore={() => (shown += PAGE)} />{/key}{/if}
			{:else}
				<p class="text-muted-foreground px-3 py-2 text-sm">{t('No issues')}</p>
			{/if}
			{#if here && !drag?.before}<div class="bg-primary h-0.5 rounded-full"></div>{/if}
		</Collapsible.Content>
	</section>
</Collapsible.Root>
