<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import { tick } from 'svelte';
	import { asksForMenu, openMenu } from '#lib/components/common/context-menu-key.ts';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import { keyAction, scrollToRow, typeAhead, visibleRange } from '#lib/domain/tree.ts';
	import { rowsOf } from '#lib/domain/wiki.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	/** All rows have this height in pixels, so that only the ones on screen have to be drawn. */
	const ROW = 28;
	const INDENT = 14;
	/** How long a pause ends the text that is being typed to find a title. */
	const TYPING_PAUSE = 500;

	const uid = $props.id();

	let box = $state<HTMLElement>();
	let height = $state(0);
	let scrollTop = $state(0);
	/** Where the keyboard is, which can be another page than the one on display. */
	let at = $state('');
	let menuOf = $state('');
	let typed = '';
	let typedAt = 0;

	const rows = $derived(rowsOf(wiki.pages, wiki.open));
	const drafts = $derived(new Set(wiki.pages.filter((p) => p.draft).map((p) => p.id)));
	const active = $derived.by(() => {
		const own = rows.findIndex((r) => r.key === at);
		return own >= 0 ? own : Math.max(rows.findIndex((r) => r.key === wiki.selected), 0);
	});
	const shown = $derived.by(() => {
		const [start, end] = visibleRange(scrollTop, height, ROW, rows.length);
		const places = Array.from({ length: end - start }, (_, i) => start + i);
		if (active < start && rows.length) places.unshift(active);
		if (active >= end && rows.length) places.push(active);
		return places;
	});
	const actions = $derived(menuOf ? wiki.actionsOf({ id: menuOf }) : []);

	// A link or a search can lead to a page that is out of sight.
	$effect(() => {
		const id = wiki.selected;
		at = id;
		void tick().then(() => {
			const i = rows.findIndex((r) => r.key === id);
			if (box && i >= 0) box.scrollTop = scrollToRow(box.scrollTop, box.clientHeight, ROW, i);
		});
	});

	function go(index: number) {
		at = rows[index].key;
		box!.scrollTop = scrollToRow(box!.scrollTop, box!.clientHeight, ROW, index);
	}

	const rowAt = (e: Event) => {
		const place = (e.target as Element).closest<HTMLElement>('[data-row]')?.dataset.row;
		return place === undefined ? undefined : rows[Number(place)];
	};

	function onkeydown(e: KeyboardEvent) {
		if (e.ctrlKey || e.altKey || e.metaKey || !rows.length) return;
		if (asksForMenu(e)) {
			e.preventDefault();
			go(active);
			void tick().then(() => openMenu(box!, document.getElementById(`${uid}-${active}`) ?? box!));
			return;
		}
		if (e.key === 'Enter' || (e.key === ' ' && e.timeStamp - typedAt > TYPING_PAUSE)) {
			e.preventDefault();
			void wiki.select(rows[active].key);
			return;
		}
		if (e.key.length === 1) {
			typed = e.timeStamp - typedAt < TYPING_PAUSE ? typed + e.key : e.key;
			typedAt = e.timeStamp;
			const index = typeAhead(rows, active, typed);
			if (index !== undefined) go(index);
			e.preventDefault();
			return;
		}
		const action = keyAction(rows, active, e.key, Math.max(Math.floor(box!.clientHeight / ROW) - 1, 1));
		if (!action && !['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight'].includes(e.key)) return;
		e.preventDefault();
		if (action?.type === 'move') go(action.index);
		else if (action?.type === 'expand') wiki.open.add(action.path);
		else if (action?.type === 'collapse') {
			at = rows[active].key;
			wiki.open.delete(action.path);
		}
	}

	function onclick(e: MouseEvent) {
		const row = rowAt(e);
		if (!row) return;
		at = row.key;
		if (row.dir && (e.target as Element).closest('[data-toggle]')) {
			if (row.expanded) wiki.open.delete(row.key);
			else wiki.open.add(row.key);
		} else void wiki.select(row.key);
	}
</script>

<ContextMenu.Root>
	<ContextMenu.Trigger tabindex={0} disabled={!rows.length}>
		{#snippet child({ props })}
			<!-- The keyboard stays on the tree, which names the active row, because a row can leave the screen. -->
			<!-- svelte-ignore a11y_click_events_have_key_events -->
			<div
				{...props}
				bind:this={box}
				bind:clientHeight={height}
				role="tree"
				tabindex="0"
				aria-label={t('Pages')}
				aria-activedescendant={rows.length ? `${uid}-${active}` : undefined}
				class="group/tree h-full overflow-auto text-sm outline-hidden select-none"
				{onkeydown}
				{onclick}
				oncontextmenu={(e) => {
					const row = e.target === box && !e.isTrusted ? rows[active] : rowAt(e);
					// Below all pages, there is nothing that a menu could be about.
					if (!row) return e.preventDefault();
					menuOf = at = row.key;
					(props.oncontextmenu as (e: MouseEvent) => void)(e);
				}}
				onscroll={() => (scrollTop = box!.scrollTop)}
			>
				<div role="none" class="relative" style:height="{rows.length * ROW}px">
					{#each shown as place (rows[place].key)}
						{const row = $derived(rows[place])}
						{const current = $derived(row.key === wiki.selected && wiki.showing !== 'trash')}
						<div
							id="{uid}-{place}"
							data-row={place}
							role="treeitem"
							aria-level={row.level}
							aria-selected={current}
							aria-expanded={row.dir ? row.expanded : undefined}
							aria-setsize={row.count}
							aria-posinset={row.position}
							title={row.name}
							class={cn(
								'hover:bg-muted absolute inset-x-1 flex cursor-default items-center gap-1 rounded-md pr-2 whitespace-nowrap',
								current && 'bg-muted font-medium',
								place === active && 'group-focus-visible/tree:ring-ring group-focus-visible/tree:ring-1 group-focus-visible/tree:ring-inset'
							)}
							style:top="{place * ROW}px"
							style:height="{ROW}px"
							style:padding-left="{(row.level - 1) * INDENT + 2}px"
						>
							{#if row.dir}
								<span data-toggle class="hover:bg-background flex size-5 shrink-0 items-center justify-center rounded" aria-hidden="true"><ChevronIcon class={cn('text-muted-foreground size-3.5', row.expanded && 'rotate-90')} /></span>
							{:else}
								<span class="size-5 shrink-0"></span>
							{/if}
							<span class="min-w-0 flex-1 truncate">{row.name}</span>
							{#if drafts.has(row.key)}<span class="size-2 shrink-0 rounded-full bg-amber-500" title={t('not saved')}><span class="sr-only">{t('not saved')}</span></span>{/if}
						</div>
					{/each}
				</div>
			</div>
		{/snippet}
	</ContextMenu.Trigger>
	<!-- On Windows, releasing the Menu key also sends a contextmenu event, to the menu that it has just opened. -->
	<ContextMenu.Content class="min-w-44" oncontextmenu={(e) => e.preventDefault()}>
		{#each actions as a (a.label)}
			<ContextMenu.Item disabled={a.disabled} variant={a.danger ? 'destructive' : 'default'} onSelect={() => void a.run()}>{a.label}</ContextMenu.Item>
		{/each}
	</ContextMenu.Content>
</ContextMenu.Root>
