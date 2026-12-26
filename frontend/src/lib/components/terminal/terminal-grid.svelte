<script lang="ts">
	import { Cursor, PreventSelection } from '@dnd-kit/dom';
	import { DragDropProvider } from '@dnd-kit/svelte';
	import { tick, untrack } from 'svelte';
	import type { SvelteSet } from 'svelte/reactivity';
	import { droppedAt, movedTo, pointerSensors, type DragOperation } from '#lib/components/common/drag.ts';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import { move, neighbour, sideAt, swap, type Side } from '#lib/domain/layout.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import type { Info } from '#lib/domain/types.ts';
	import { focusTerminal } from '#lib/state/terminal.ts';
	import { isOnScreen } from '#lib/domain/visible.ts';
	import TerminalTile from '#lib/components/terminal/terminal-tile.svelte';

	interface Props {
		onclose: (t: Info) => void;
		/** Gets the names of the tiles that are not scrolled out of sight. */
		onScreen: SvelteSet<string>;
	}

	let { onclose, onScreen }: Props = $props();

	const MIN_ROW_HEIGHT = 200;

	// The grid is only rebuilt when terminals change place. While a divider is dragged, paneforge
	// owns the sizes, so size changes must not trigger a rebuild.
	const shape = $derived(JSON.stringify([projects.project?.id, projects.rows.map((r) => r.tiles.map((t) => t.name))]));

	type PaneGroup = ReturnType<typeof Resizable.PaneGroup>;
	let rowPanes = $state.raw<PaneGroup>();
	let columnPanes = $state<(PaneGroup | undefined)[]>([]);

	let drag = $state.raw<{ name: string; over?: string; side?: Side }>();

	const terminal = (name: string) => projects.terminals.find((t) => t.name === name);

	const heights = () => projects.rows.map((r) => r.height);
	const widths = (row: number) => projects.rows[row]?.tiles.map((t) => t.width) ?? [];

	/** Whether the same panes have other sizes. */
	const resized = (a: number[], b: number[]) => a.length === b.length && a.some((n, i) => Math.abs(n - b[i]) >= 0.01);

	// Tidying up can change only sizes. They are applied to the panes on screen, because a rebuild
	// would remount the terminals. While a divider is dragged, the sizes are already the same.
	$effect(() => {
		const wanted = [heights(), ...projects.rows.map((_, i) => widths(i))];
		untrack(() => {
			[rowPanes, ...columnPanes].forEach((group, i) => {
				if (group && wanted[i] && resized(wanted[i], group.getLayout())) group.setLayout(wanted[i]);
			});
		});
	});

	function resizeRows(sizes: number[]) {
		if (!resized(sizes, heights())) return;
		projects.arrange(projects.rows.map((r, i) => ({ ...r, height: sizes[i] })));
	}

	function resizeColumns(row: number, sizes: number[]) {
		if (!resized(sizes, widths(row))) return;
		projects.arrange(
			projects.rows.map((r, i) => (i === row ? { ...r, tiles: r.tiles.map((t, j) => ({ ...t, width: sizes[j] })) } : r))
		);
	}

	function target(x: number, y: number, name: string) {
		const tile = document.elementFromPoint(x, y)?.closest<HTMLElement>('[data-tile]');
		if (!tile || tile.dataset.tile === name) return {};
		return { over: tile.dataset.tile, side: sideAt(tile.getBoundingClientRect(), x, y) };
	}

	const sensors = pointerSensors((e) => (e.target as Element).closest('[data-action]') !== null);

	// The library only follows the pointer. It finds no targets without moving the tile itself, which must stay.
	function aim({ source, position }: DragOperation) {
		if (!source) return;
		const name = String(source.id);
		drag = { name, ...target(position.current.x, position.current.y, name) };
	}

	function release(end: DragOperation, canceled: boolean) {
		if (!canceled) aim(end);
		const dropped = drag;
		drag = undefined;
		if (!dropped || canceled) return;
		if (dropped.over && dropped.side) projects.arrange(move(projects.rows, dropped.name, dropped.over, dropped.side));
		const t = terminal(dropped.name);
		if (!t) return;
		projects.select(t);
		focusTerminal(t.id);
	}

	/** A grid with many rows scrolls, so a tile can be out of sight. */
	const watch = (name: string) => (node: HTMLElement) => {
		const observer = new IntersectionObserver(
			(entries) => {
				const e = entries.at(-1)!;
				if (isOnScreen(e.intersectionRect.height, e.boundingClientRect.height, e.rootBounds?.height ?? 0)) onScreen.add(name);
				else onScreen.delete(name);
			},
			{ root: node.closest('[data-scroll]'), threshold: Array.from({ length: 101 }, (_, i) => i / 100) }
		);
		observer.observe(node);
		return () => {
			observer.disconnect();
			onScreen.delete(name);
		};
	};

	async function step(name: string, by: -1 | 1) {
		const other = neighbour(projects.rows, name, by);
		if (!other) return;
		projects.arrange(swap(projects.rows, name, other));
		await tick();
		document.querySelector<HTMLElement>(`[data-grip="${name}"]`)?.focus();
	}
</script>

<DragDropProvider {sensors} plugins={[Cursor, PreventSelection]} onDragMove={(e) => aim(movedTo(e))} onDragEnd={(e) => release(droppedAt(e), e.canceled)}>
	{#if projects.maximized}
		<div class="h-full p-2">
			<TerminalTile terminal={projects.maximized} onclose={() => onclose(projects.maximized!)} />
		</div>
	{:else}
		<div class="h-full overflow-y-auto p-2" data-scroll>
			{#key shape}
				{const initial = untrack(() => projects.rows)}
				<div class="h-full" style:min-height="{initial.length * MIN_ROW_HEIGHT}px">
					<Resizable.PaneGroup bind:this={rowPanes} direction="vertical" onLayoutChange={resizeRows}>
						{#each initial as row, i (row.tiles[0].name)}
							{#if i}<Resizable.Handle class="my-1 bg-transparent" withHandle />{/if}
							<Resizable.Pane defaultSize={row.height} minSize={Math.min(15, 100 / initial.length)} order={i}>
								<Resizable.PaneGroup bind:this={columnPanes[i]} direction="horizontal" onLayoutChange={(sizes) => resizeColumns(i, sizes)}>
									{#each row.tiles as tile, j (tile.name)}
										{const t = $derived(terminal(tile.name))}
										{#if j}<Resizable.Handle class="mx-1 bg-transparent" withHandle />{/if}
										<Resizable.Pane defaultSize={tile.width} minSize={15} order={j}>
											{#if t}
												<div class="h-full" {@attach watch(tile.name)}>
													<TerminalTile
														terminal={t}
														onclose={() => onclose(t)}
														onstep={(by) => step(tile.name, by)}
														dragging={drag?.name === tile.name}
														dropSide={drag?.over === tile.name ? drag.side : undefined}
													/>
												</div>
											{/if}
										</Resizable.Pane>
									{/each}
								</Resizable.PaneGroup>
							</Resizable.Pane>
						{/each}
					</Resizable.PaneGroup>
				</div>
			{/key}
		</div>
	{/if}
</DragDropProvider>
