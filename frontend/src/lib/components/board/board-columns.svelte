<script lang="ts">
	import BoardColumn from '#lib/components/board/board-column.svelte';
	import IssueDrag from '#lib/components/board/issue-drag.svelte';
	import IssueMenu from '#lib/components/board/issue-menu.svelte';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import { boards } from '#lib/state/board.svelte.ts';
	import { tn } from '#lib/domain/i18n/index.ts';

	const inColumn = $derived(Map.groupBy(boards.cards.filter((c) => c.kind !== 'epic'), (c) => c.column));
	const left = $derived(boards.filtered ? 0 : (boards.view?.left ?? 0));

	/** The arrow keys go from card to card. */
	function onkeydown(e: KeyboardEvent) {
		if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
		const card = (e.target as HTMLElement).closest<HTMLElement>('[data-card]');
		if (!card || (e.target as HTMLElement).getAttribute('role') !== 'button') return;
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			return (e.target as HTMLElement).click();
		}
		const column = card.closest<HTMLElement>('[data-column]')!;
		const cards = (of: Element) => [...of.querySelectorAll<HTMLElement>('[data-card]')];
		const at = cards(column).indexOf(card);
		let next: HTMLElement | undefined;
		if (e.key === 'ArrowDown') next = cards(column)[at + 1];
		else if (e.key === 'ArrowUp') next = cards(column)[at - 1];
		else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
			const all = [...(e.currentTarget as HTMLElement).querySelectorAll('[data-column]')];
			const rest = e.key === 'ArrowRight' ? all.slice(all.indexOf(column) + 1) : all.slice(0, all.indexOf(column)).reverse();
			const other = rest.map(cards).find((list) => list.length);
			next = other?.[Math.min(at, other.length - 1)];
		} else return;
		e.preventDefault();
		next?.querySelector<HTMLElement>('[role=button]')?.focus();
	}
</script>

<IssueMenu class="h-full">
	<IssueDrag class="h-full">
		{#snippet children(drag)}
			<ScrollArea orientation="horizontal" class="h-full [&_[data-slot=scroll-area-viewport]>div]:h-full">
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div class="flex h-full gap-3 p-3" {onkeydown}>
					{#each boards.columns as column (column.id)}
						<BoardColumn {column} cards={inColumn.get(column.id) ?? []} {drag} />
					{/each}
					{#if left}<p class="text-muted-foreground w-40 shrink-0 pt-2 text-xs">{tn(left, '{count} older done issue. Search to find it.', '{count} older done issues. Search to find them.')}</p>{/if}
				</div>
			</ScrollArea>
		{/snippet}
	</IssueDrag>
</IssueMenu>
