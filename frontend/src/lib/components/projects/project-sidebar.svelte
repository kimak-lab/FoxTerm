<script lang="ts">
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import BellOffIcon from '@lucide/svelte/icons/bell-off';
	import CableIcon from '@lucide/svelte/icons/cable';
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import UpdateIcon from '@lucide/svelte/icons/circle-arrow-up';
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import PinIcon from '@lucide/svelte/icons/pin';
	import ScreenIcon from '@lucide/svelte/icons/monitor';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import PeopleIcon from '@lucide/svelte/icons/users';
	import { onDestroy, tick } from 'svelte';
	import { browserUses } from '#lib/state/browser-uses.svelte.ts';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import ProjectMenu from '#lib/components/projects/project-menu.svelte';
	import type { ProjectActions } from '#lib/state/shell.svelte.ts';
	import SidebarResizer from '#lib/components/shell/sidebar-resizer.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { drop, hit, step, type Place } from '#lib/domain/order.ts';
	import { inProject, nameOf } from '#lib/domain/people.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { Connection } from '#lib/infra/backend.ts';
	import { connectionLabel, needsYou, statusColor, statusLabel } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import type { Computer, Info, Project } from '#lib/domain/types.ts';
	import { focusTerminal } from '#lib/state/terminal.ts';
	import { updates } from '#lib/state/update.svelte.ts';
	import { cn } from '#lib/utils.js';
	import logo from '../../../../../build/logo.svg';

	interface Props {
		/** Whether the settings are shown instead of the terminals. */
		settingsOpen: boolean;
		/** Without a computer, the project is for this one. */
		onnewproject: (computer?: Computer) => void;
		actions: ProjectActions;
		onaddcomputer: () => void;
		onconnect: (computer: Computer) => void;
		onscreen: (computer: Computer) => void;
		/** Opens a terminal in which the user can log in. */
		onlogin: (computer: Computer) => void;
		onremovecomputer: (computer: Computer) => void;
		onupdate: () => void;
	}

	let { settingsOpen = $bindable(), onnewproject, actions, onaddcomputer, onconnect, onscreen, onlogin, onremovecomputer, onupdate }: Props = $props();

	const waiting = (p: Project) => p.terminals?.filter(needsYou).length ?? 0;

	const portsOnLabel = (count: number) => `${count} ${count === 1 ? 'port' : 'ports'} on`;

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
		const list = projects.siblings(p.id);
		const now = list.find((q) => q.id === p.id);
		const group = list.filter((q) => q.pinned === now?.pinned);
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
		const to = step(projects.siblings(p.id), p.id, by);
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
			const to = at && drop(projects.siblings(p.id), p.id, at.over, at.after);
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

{#snippet rows(list: Project[])}
	{#each list as p, i (p.id)}
		{const ports = $derived(projects.portsOn(p.id))}
		{const using = $derived(browserUses.in(p).map((u) => u.info.name).join(', '))}
		{const people = $derived(inProject(presence.of(p.id), p))}
		{#if !p.pinned && list[i - 1]?.pinned}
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
							{#if settings.muted(p.id)}
								<span class="text-muted-foreground shrink-0" title="Notifications muted">
									<BellOffIcon class="size-3.5!" /><span class="sr-only">Notifications muted</span>
								</span>
							{/if}
							{#if using}
								<span class="shrink-0 text-blue-600 dark:text-blue-400" title="Browser in use by {using}">
									<BrowserInUseIcon class="size-3.5!" /><span class="sr-only">Browser in use by {using}</span>
								</span>
							{/if}
							{#if people.length}
								{const here = $derived(`${people.map(nameOf).join(', ')} ${people.length === 1 ? 'is' : 'are'} here`)}
								<span class="text-muted-foreground flex shrink-0 items-center gap-0.5 text-xs" title={here}>
									<PeopleIcon class="size-3.5!" /><span aria-hidden="true">{people.length}</span><span class="sr-only">{here}</span>
								</span>
							{/if}
							{#if ports}
								<span class="text-muted-foreground flex shrink-0 items-center gap-0.5 text-xs" title={portsOnLabel(ports)}>
									<CableIcon class="size-3.5!" /><span aria-hidden="true">{ports}</span><span class="sr-only">{portsOnLabel(ports)}</span>
								</span>
							{/if}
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
											<KindIcon kind={t.kind} named />
											<span class="truncate">{t.name}</span>
											{#if browserUses.of(t.id)}
												<span class="shrink-0 text-blue-600 dark:text-blue-400" title="Using the browser">
													<BrowserInUseIcon class="size-3.5!" /><span class="sr-only">Using the browser</span>
												</span>
											{/if}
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
{/snippet}

<Sidebar.Root>
	<Sidebar.Header class="h-11 flex-row items-center border-b px-3">
		<img src={logo} alt="" class="size-5" />
		<h1 class="text-sm font-medium">Projects</h1>
	</Sidebar.Header>
	<Sidebar.Content>
		<Sidebar.Group>
			<Sidebar.Menu>
				{@render rows(projects.local)}
			</Sidebar.Menu>
		</Sidebar.Group>
		{#each projects.computers as c (c.id)}
			{const online = $derived(c.status === Connection.Online)}
			<Sidebar.Group data-computer={c.name} role="group" aria-label="Computer {c.name}" class="border-t">
				<div class="flex items-center gap-1 pl-2 text-xs">
					<LaptopIcon class="text-muted-foreground size-3.5 shrink-0" />
					<h2 class="min-w-0 truncate font-medium" title={c.address}>{c.name}</h2>
					<span class={cn('ml-1 min-w-0 flex-1 truncate', online ? 'text-emerald-600 dark:text-emerald-400' : 'text-muted-foreground')} role="status">
						{connectionLabel[c.status]}
					</span>
					<Button variant="ghost" size="icon-xs" disabled={!online} aria-label="Open screen of {c.name}" title="Open screen" onclick={() => onscreen(c)}>
						<ScreenIcon />
					</Button>
					<Button variant="ghost" size="icon-xs" disabled={!online} aria-label="New project on {c.name}" title="New project" onclick={() => onnewproject(c)}>
						<PlusIcon />
					</Button>
					<Button variant="ghost" size="icon-xs" aria-label="Remove computer {c.name}" title="Remove computer" onclick={() => onremovecomputer(c)}>
						<TrashIcon />
					</Button>
				</div>
				{#if !online && c.message}
					<div class="grid gap-1.5 px-2 pt-1 pb-2 text-xs">
						<p class="text-muted-foreground line-clamp-6 whitespace-pre-line wrap-anywhere" title={c.message}>{c.message}</p>
						<div class="flex gap-1.5">
							<Button variant="outline" size="xs" onclick={() => onconnect(c)}>Connect now</Button>
							{#if c.login}<Button variant="outline" size="xs" onclick={() => onlogin(c)}>Log in…</Button>{/if}
						</div>
					</div>
				{/if}
				<Sidebar.Menu class={cn(!online && 'opacity-60')}>
					{@render rows(c.projects ?? [])}
				</Sidebar.Menu>
			</Sidebar.Group>
		{/each}
	</Sidebar.Content>
	<p class="sr-only" aria-live="polite">{announcement}</p>
	<Sidebar.Footer>
		{#if updates.available}
			<Sidebar.MenuButton onclick={onupdate}><UpdateIcon /> Update to v{updates.available.version}</Sidebar.MenuButton>
		{/if}
		<Sidebar.MenuButton variant="outline" onclick={() => onnewproject()}><PlusIcon /> New project</Sidebar.MenuButton>
		<Sidebar.MenuButton onclick={onaddcomputer}><LaptopIcon /> Add computer</Sidebar.MenuButton>
		<Sidebar.MenuButton isActive={settingsOpen} onclick={() => (settingsOpen = true)}><SettingsIcon /> Settings</Sidebar.MenuButton>
	</Sidebar.Footer>
	<SidebarResizer />
</Sidebar.Root>
