<script lang="ts" module>
	/** What is being dragged, and where it would go: into a column, before a card or at the end. */
	export interface Dragged {
		ids: string[];
		column?: string;
		before?: string;
		/** Where the pointer is. */
		x: number;
		y: number;
	}
</script>

<script lang="ts">
	import { AutoScroller, Cursor, DragDropManager, PreventSelection } from '@dnd-kit/dom';
	import { DragDropProvider } from '@dnd-kit/svelte';
	import { onDestroy, type Snippet } from 'svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { droppedAt, movedTo, pointerSensors, type DragOperation } from '#lib/components/common/drag.ts';
	import { dropped } from '#lib/domain/board.ts';
	import { boards } from '#lib/state/board.svelte.ts';

	// Inside, [data-column] is a column and [data-card] an issue. [data-next] is the first issue that a column does not show yet.
	let { children, class: className }: { children: Snippet<[Dragged | undefined]>; class?: string } = $props();

	let drag = $state.raw<Dragged>();
	let root = $state<HTMLElement>();
	const manager = new DragDropManager();
	onDestroy(() => manager.destroy());
	const sensors = pointerSensors((e) => !boards.writable || !!(e.target as HTMLElement).closest('button, input, a, [role=checkbox]'));
	const plugins = [AutoScroller, Cursor, PreventSelection];

	function aim({ source, position: { current: { x, y } } }: DragOperation) {
		if (!source || !root) return;
		const id = String(source.id);
		const ids = boards.picked.has(id) ? boards.all.filter((c) => boards.picked.has(c.id) && c.kind !== 'epic').map((c) => c.id) : [id];
		drag = { ids, x, y };
		for (const column of root.querySelectorAll<HTMLElement>('[data-column]')) {
			const box = column.getBoundingClientRect();
			if (x < box.left || x > box.right || y < box.top || y > box.bottom) continue;
			let before = column.dataset.next;
			for (const card of column.querySelectorAll<HTMLElement>('[data-card]')) {
				const r = card.getBoundingClientRect();
				if (card.dataset.card !== id && y < (r.top + r.bottom) / 2) {
					before = card.dataset.card;
					break;
				}
			}
			drag = { ids, column: column.dataset.column, before, x, y };
			return;
		}
	}

	function release(operation: DragOperation, canceled: boolean) {
		if (!canceled) aim(operation);
		const d = drag;
		drag = undefined;
		if (canceled || !d?.column) return;
		const { column } = d;
		const list = boards.cards.filter((c) => c.column === column && c.kind !== 'epic');
		void boards.move(dropped(list, d.ids, column, d.before));
	}

	const cancel = () => manager.actions.stop({ canceled: true });
</script>

<svelte:window onblur={cancel} oncontextmenucapture={cancel} />

<DragDropProvider {manager} {sensors} {plugins} onDragMove={(e) => aim(movedTo(e))} onDragEnd={(e) => release(droppedAt(e), e.canceled)}>
	<div bind:this={root} class={className}>{@render children(drag)}</div>
	{#if drag}
		<!-- What is in the hand of the user. The card itself stays where it was until it is dropped. -->
		<Card.Root size="sm" class="bg-popover pointer-events-none fixed top-0 left-0 z-50 w-56 rounded-lg shadow-lg" style="transform: translate({drag.x + 8}px, {drag.y + 8}px)" aria-hidden="true">
			<Card.Header class="flex items-center gap-2">
				<Card.Title class="min-w-0 flex-1 truncate text-sm font-normal">{boards.all.find((c) => c.id === drag?.ids[0])?.title}</Card.Title>
				{#if drag.ids.length > 1}<Badge>{drag.ids.length}</Badge>{/if}
			</Card.Header>
		</Card.Root>
	{/if}
</DragDropProvider>
