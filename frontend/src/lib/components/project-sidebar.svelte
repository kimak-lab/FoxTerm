<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import UpdateIcon from '@lucide/svelte/icons/circle-arrow-up';
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import PinIcon from '@lucide/svelte/icons/pin';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import { onDestroy, tick } from 'svelte';
	import ProjectMenu, { type ProjectActions } from '#lib/components/project-menu.svelte';
	import SidebarResizer from '#lib/components/sidebar-resizer.svelte';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { drop, hit, step, type Place } from '#lib/order.ts';
	import { Kind, needsYou, projects, statusColor, statusLabel, type Info, type Project } from '#lib/projects.svelte.ts';
	import { focusTerminal } from '#lib/terminal.ts';
	import { updates } from '#lib/update.svelte.ts';
	import { cn } from '#lib/utils.js';
	import logo from '../../../../build/logo.svg';

	interface Props {
		/** Whether the settings are shown instead of the terminals. */
		settingsOpen: boolean;
		onnewproject: () => void;
		actions: ProjectActions;
		onupdate: () => void;
	}

	let { settingsOpen = $bindable(), onnewproject, actions, onupdate }: Props = $props();

	const waiting = (p: Project) => p.terminals?.filter(needsYou).length ?? 0;

	function show(p: Project) {
		settingsOpen = false;
		projects.show(p.id);
	}

	function select(t: Info) {
		settingsOpen = false;
		projects.select(t);
		focusTerminal(t.id);
	}

	/** Distance before a press counts as a drag, so that a plain click stays a click. */
	const DRAG_START = 5;
	/** Distance from the top or bottom at which the list scrolls during a drag, and pixels per frame. */
	const SCROLL_EDGE = 32;
	const SCROLL_STEP = 8;

	/** Without a place to go, dropping changes nothing. */
	let drag = $state.raw<{ id: string; to?: Place; over?: string; after?: boolean }>();
	let stopDrag: (() => void) | undefined;
	let announcement = $state('');

	onDestroy(() => stopDrag?.());

	/** Whether an event comes from the project itself, not from its other buttons or its terminals. */
	const onProject = (e: Event) => !!(e.target as Element).closest('[data-sidebar=menu-button]');

	async function move(p: Project, to: Place) {
		actions.move(p, to);
		await tick();
		const now = projects.list.find((q) => q.id === p.id);
		const group = projects.list.filter((q) => q.pinned === now?.pinned);
		if (now) announcement = `${p.name}, ${now.pinned ? 'pinned, ' : ''}position ${group.indexOf(now) + 1} of ${group.length}`;
	}

	/** Moves a project that has the focus. It would lose the focus, because its element changes place. */
	async function moveFocused(p: Project, to: Place) {
		await move(p, to);
		document.querySelector<HTMLElement>(`[data-project="${p.id}"] [data-sidebar=menu-button]`)?.focus();
	}

	function onkeydown(e: KeyboardEvent, p: Project) {
		const by = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : undefined;
		if (!by || !e.altKey || e.ctrlKey || e.shiftKey || e.metaKey || !onProject(e)) return;
		e.preventDefault();
		const to = step(projects.list, p.id, by);
		if (to) void moveFocused(p, to);
	}

	function grab(e: PointerEvent, p: Project) {
		// Touch scrolls the list, and a long press opens the menu.
		if (e.button !== 0 || e.pointerType === 'touch' || !onProject(e)) return;
		const list = (e.target as Element).closest('[data-sidebar=content]');
		if (!list) return;
		stopDrag?.();
		const stop = new AbortController();
		const options = { signal: stop.signal };
		let { clientX: x, clientY: y } = e;
		let frame = 0;

		const aim = () => {
			const box = list.getBoundingClientRect();
			const rows = Array.from(list.querySelectorAll<HTMLElement>('[data-project]'), (row) => {
				const { top, bottom } = row.getBoundingClientRect();
				return { id: row.dataset.project!, top, bottom };
			});
			const at = x >= box.left && x <= box.right ? hit(rows, y) : undefined;
			const to = at && drop(projects.list, p.id, at.over, at.after);
			drag = to ? { id: p.id, to, ...at } : { id: p.id };
		};
		const scroll = () => {
			const box = list.getBoundingClientRect();
			const by = y < box.top + SCROLL_EDGE ? -SCROLL_STEP : y > box.bottom - SCROLL_EDGE ? SCROLL_STEP : 0;
			if (by) {
				list.scrollTop += by;
				aim();
			}
			frame = requestAnimationFrame(scroll);
		};
		const finish = () => {
			stop.abort();
			cancelAnimationFrame(frame);
			drag = stopDrag = undefined;
			document.body.style.cursor = '';
		};
		stopDrag = finish;

		addEventListener(
			'pointermove',
			(m) => {
				if (!drag && Math.hypot(m.clientX - e.clientX, m.clientY - e.clientY) < DRAG_START) return;
				({ clientX: x, clientY: y } = m);
				if (!drag) {
					document.body.style.cursor = 'grabbing';
					frame = requestAnimationFrame(scroll);
				}
				aim();
			},
			options
		);
		addEventListener(
			'pointerup',
			() => {
				if (!drag) return finish();
				// The list may have changed since the pointer last moved.
				aim();
				const { to } = drag;
				finish();
				// Releasing over the same project is also a click, which would show it.
				const click = new AbortController();
				addEventListener('click', (c) => c.stopPropagation(), { signal: click.signal, capture: true });
				setTimeout(() => click.abort());
				if (to) void moveFocused(p, to);
			},
			options
		);
		for (const type of ['pointercancel', 'contextmenu', 'blur']) addEventListener(type, finish, options);
		addEventListener(
			'keydown',
			(k) => {
				if (!drag || k.key !== 'Escape') return;
				k.preventDefault();
				k.stopPropagation();
				finish();
			},
			{ ...options, capture: true }
		);
	}
</script>

<Sidebar.Root>
	<Sidebar.Header class="h-11 flex-row items-center border-b px-3">
		<img src={logo} alt="" class="size-5" />
		<h1 class="text-sm font-medium">Projects</h1>
	</Sidebar.Header>
	<Sidebar.Content>
		<Sidebar.Group>
			<Sidebar.Menu>
				{#each projects.list as p, i (p.id)}
					{#if !p.pinned && projects.list[i - 1]?.pinned}
						<li role="separator" class="bg-sidebar-border mx-2 my-1 h-px"></li>
					{/if}
					<Collapsible.Root open class="group/collapsible">
						<Sidebar.MenuItem
							data-project={p.id}
							class={cn(drag?.id === p.id && 'opacity-40')}
							onpointerdown={(e) => grab(e, p)}
							onkeydown={(e) => onkeydown(e, p)}
						>
							{#if drag?.over === p.id}
								<div class={cn('bg-primary pointer-events-none absolute inset-x-0 z-10 h-0.5 rounded-full', drag.after ? '-bottom-px' : '-top-px')}></div>
							{/if}
							<ProjectMenu project={p} actions={{ ...actions, move }}>
								{#snippet trigger({ props })}
									<Sidebar.MenuButton
										{...props}
										class={cn(props.class as string, 'data-open:bg-sidebar-accent pr-14')}
										isActive={!settingsOpen && p.id === projects.project?.id}
										title={p.path}
										aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
										onclick={() => show(p)}
									>
										{#if p.pinned}<PinIcon /><span class="sr-only">Pinned</span>{:else}<FolderIcon />{/if}
										<span class="truncate">{p.name}</span>
										{#if waiting(p)}
											<span class="ml-auto shrink-0 text-xs text-amber-600 dark:text-amber-400 group-data-[state=open]/collapsible:hidden">{waiting(p)} waiting</span>
										{/if}
									</Sidebar.MenuButton>
								{/snippet}
							</ProjectMenu>
							<Sidebar.MenuAction class="right-7" aria-label="New terminal in {p.name}" title="New terminal" onclick={() => actions.newTerminal(p)}>
								<PlusIcon />
							</Sidebar.MenuAction>
							<Collapsible.Trigger>
								{#snippet child({ props })}
									<Sidebar.MenuAction {...props} aria-label="Toggle {p.name}">
										<ChevronIcon class="transition-transform group-data-[state=open]/collapsible:rotate-90" />
									</Sidebar.MenuAction>
								{/snippet}
							</Collapsible.Trigger>
							<Collapsible.Content>
								<Sidebar.MenuSub class="mr-0 pr-0">
									{#each p.terminals ?? [] as t (t.name)}
										<Sidebar.MenuSubItem>
											<Sidebar.MenuSubButton
												size="sm"
												isActive={!settingsOpen && p.id === projects.project?.id && t.name === projects.current?.name}
											>
												{#snippet child({ props })}
													<button {...props} class={cn(props.class as string, 'w-full')} onclick={() => select(t)}>
														{#if t.kind === Kind.Shell}<TerminalIcon />{:else}<BotIcon />{/if}
														<span class="truncate">{t.name}</span>
														<span class={cn('ml-auto shrink-0', statusColor(t))}>{statusLabel[t.status]}</span>
													</button>
												{/snippet}
											</Sidebar.MenuSubButton>
										</Sidebar.MenuSubItem>
									{:else}
										<li class="text-muted-foreground px-2 py-1 text-xs">No terminals yet</li>
									{/each}
								</Sidebar.MenuSub>
							</Collapsible.Content>
						</Sidebar.MenuItem>
					</Collapsible.Root>
				{/each}
			</Sidebar.Menu>
		</Sidebar.Group>
	</Sidebar.Content>
	<p class="sr-only" aria-live="polite">{announcement}</p>
	<Sidebar.Footer>
		{#if updates.available}
			<Sidebar.MenuButton onclick={onupdate}><UpdateIcon /> Update to v{updates.available.version}</Sidebar.MenuButton>
		{/if}
		<Sidebar.MenuButton variant="outline" onclick={onnewproject}><PlusIcon /> New project</Sidebar.MenuButton>
		<Sidebar.MenuButton isActive={settingsOpen} onclick={() => (settingsOpen = true)}><SettingsIcon /> Settings</Sidebar.MenuButton>
	</Sidebar.Footer>
	<SidebarResizer />
</Sidebar.Root>
