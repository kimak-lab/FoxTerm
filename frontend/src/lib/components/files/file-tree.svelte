<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import FileIcon from '@lucide/svelte/icons/file';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import { tick, untrack } from 'svelte';
	import { asksForMenu, openMenu } from '#lib/components/common/context-menu-key.ts';
	import OpenInMenu from '#lib/components/editors/open-in-menu.svelte';
	import FileName from '#lib/components/files/file-name.svelte';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import type { Place } from '#lib/domain/editors.ts';
	import type { Project } from '#lib/domain/types.ts';
	import type { ProjectFiles } from '#lib/state/files.svelte.ts';
	import { visibleName } from '#lib/domain/names.ts';
	import { flatten, indexOf, keyAction, scrollToRow, typeAhead, visibleRange, type Action, type Row } from '#lib/domain/tree.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	let { project, files, label }: { project: Project; files: ProjectFiles; label: string } = $props();

	/** All rows have this height in pixels, so that only the ones on screen have to be drawn. */
	const ROW = 24;
	const INDENT = 12;
	/** How long a pause ends the text that is being typed to find a name. */
	const TYPING_PAUSE = 500;

	const id = $props.id();

	let box = $state<HTMLElement>();
	let height = $state(0);
	let scrollTop = $state(0);
	let typed = '';
	let typedAt = 0;

	const rows = $derived(flatten(files.folders, files.expanded));
	const active = $derived(indexOf(rows, files.active));
	/** The rows to draw, by their place. The active one is always there, because the tree refers to it. */
	const shown = $derived.by(() => {
		const [start, end] = visibleRange(scrollTop, height, ROW, rows.length);
		const places = Array.from({ length: end - start }, (_, i) => start + i);
		if (active < start && rows.length) places.unshift(active);
		if (active >= end && rows.length) places.push(active);
		return places;
	});

	/** Lists the folders again each time the tree appears, and puts it back as it was. */
	const appear = (node: HTMLElement) =>
		untrack(() => {
			files.refresh();
			scrollTop = files.scrollTop;
			void tick().then(() => (node.scrollTop = files.scrollTop));
			if (files.wantsFocus) node.focus();
			files.wantsFocus = false;
		});

	function go(index: number) {
		files.active = rows[index].key;
		box!.scrollTop = scrollToRow(box!.scrollTop, box!.clientHeight, ROW, index);
	}

	function run(action: Action) {
		if (action.type === 'move') go(action.index);
		else if (action.type === 'expand') files.expand(action.path);
		else if (action.type === 'collapse') files.collapse(action.path);
		else if (action.type === 'open') files.file = action.path;
		else void files.load(action.path);
	}

	/** What the menu is about. */
	let menuOf = $state.raw<Place>({ path: '', folder: true });

	const rowAt = (e: Event) => {
		const place = (e.target as Element).closest<HTMLElement>('[data-row]')?.dataset.row;
		return place === undefined ? undefined : rows[Number(place)];
	};

	/** Below all rows, and on a note about a folder, the menu is about that folder. */
	function aboutRow(row?: Row) {
		if (row) files.active = row.key;
		menuOf = { path: row?.path ?? '', folder: row?.kind !== 'entry' || row.dir };
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.ctrlKey || e.altKey || e.metaKey) return;
		if (asksForMenu(e)) {
			e.preventDefault();
			go(active);
			// The row may only be drawn once the tree has scrolled to it.
			void tick().then(() => openMenu(box!, document.getElementById(`${id}-${active}`) ?? box!));
			return;
		}
		// A space is part of a name while a name is being typed.
		const typing = e.key.length === 1 && (e.key !== ' ' || (typed !== '' && e.timeStamp - typedAt < TYPING_PAUSE));
		if (typing) {
			typed = e.timeStamp - typedAt < TYPING_PAUSE ? typed + e.key : e.key;
			typedAt = e.timeStamp;
			const index = typeAhead(rows, active, typed);
			if (index !== undefined) go(index);
			e.preventDefault();
			return;
		}
		const action = keyAction(rows, active, e.key, Math.max(Math.floor(box!.clientHeight / ROW) - 1, 1));
		// Also without an action, these keys must not scroll the tree away from the active row.
		if (!action && !['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', ' '].includes(e.key)) return;
		e.preventDefault();
		if (action) {
			// The row stays the same when its folder is opened or closed.
			files.active = rows[active].key;
			run(action);
		}
	}

	function onclick(e: MouseEvent) {
		const place = (e.target as Element).closest<HTMLElement>('[data-row]')?.dataset.row;
		const row = place === undefined ? undefined : rows[Number(place)];
		if (!row) return;
		files.active = row.key;
		const action = keyAction(rows, Number(place), 'Enter', 0);
		if (action) run(action);
	}

	const retry = $derived(t('Press Enter to try again.'));
	const title = (row: Row) =>
		row.kind === 'entry' ? visibleName(row.path) : row.kind === 'error' ? `${row.text} ${retry}` : row.text;
</script>

<ContextMenu.Root>
	<ContextMenu.Trigger tabindex={0}>
		{#snippet child({ props })}
			<!-- The keyboard stays on the tree, which names the active row, because a row can leave the screen. -->
			<!-- svelte-ignore a11y_click_events_have_key_events -->
			<div
				{...props}
				bind:this={box}
				bind:clientHeight={height}
				role="tree"
				tabindex="0"
				aria-label={label}
				aria-activedescendant={rows.length ? `${id}-${active}` : undefined}
				class="group/tree h-full overflow-auto text-xs outline-hidden select-none"
				{onkeydown}
				{onclick}
				oncontextmenu={(e) => {
					// With the keyboard, the event is on the tree itself, and the menu is about the active row.
					aboutRow(e.target === box && !e.isTrusted ? rows[active] : rowAt(e));
					(props.oncontextmenu as (e: MouseEvent) => void)(e);
				}}
				onscroll={() => (scrollTop = files.scrollTop = box!.scrollTop)}
				{@attach appear}
			>
				<div role="none" class="relative" style:height="{rows.length * ROW}px">
					{#each shown as place (rows[place].key)}
						{const row = $derived(rows[place])}
						<div
							id="{id}-{place}"
							data-row={place}
							role="treeitem"
							aria-level={row.level}
							aria-selected={place === active}
							aria-expanded={row.kind === 'entry' && row.dir ? row.expanded : undefined}
							aria-setsize={row.kind === 'entry' ? row.count : undefined}
							aria-posinset={row.kind === 'entry' ? row.position : undefined}
							title={title(row)}
							class={cn(
								'hover:bg-muted absolute inset-x-0 flex cursor-default items-center gap-1 pr-2 whitespace-nowrap',
								place === active && 'bg-muted group-focus-visible/tree:ring-ring group-focus-visible/tree:ring-1 group-focus-visible/tree:ring-inset'
							)}
							style:top="{place * ROW}px"
							style:height="{ROW}px"
							style:padding-left="{(row.level - 1) * INDENT + 4}px"
						>
							{#if row.kind === 'entry'}
								{#if row.dir}
									<ChevronIcon class={cn('text-muted-foreground size-3.5 shrink-0', row.expanded && 'rotate-90')} />
									{#if row.expanded}<FolderOpenIcon class="size-3.5 shrink-0" />{:else}<FolderIcon class="size-3.5 shrink-0" />{/if}
								{:else}
									<span class="size-3.5 shrink-0"></span>
									<FileIcon class="text-muted-foreground size-3.5 shrink-0" />
								{/if}
								<span class="min-w-0 truncate"><FileName name={row.name} /></span>
							{:else}
								<span class="size-3.5 shrink-0"></span>
								<span class={cn('min-w-0 truncate italic', row.kind === 'error' ? 'text-destructive' : 'text-muted-foreground')}>
									{row.text}{#if row.kind === 'error'}&nbsp;{retry}{/if}
								</span>
							{/if}
						</div>
					{/each}
				</div>
			</div>
		{/snippet}
	</ContextMenu.Trigger>
	<!-- On Windows, releasing the Menu key also sends a contextmenu event, to the menu that it has just opened. -->
	<ContextMenu.Content class="min-w-44" aria-label={menuOf.path ? visibleName(menuOf.path) : label} oncontextmenu={(e) => e.preventDefault()}>
		<OpenInMenu {project} place={menuOf} quick />
	</ContextMenu.Content>
</ContextMenu.Root>
