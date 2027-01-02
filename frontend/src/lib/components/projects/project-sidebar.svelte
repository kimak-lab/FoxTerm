<script lang="ts">
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import BotIcon from '@lucide/svelte/icons/bot';
	import BellOffIcon from '@lucide/svelte/icons/bell-off';
	import FailedIcon from '@lucide/svelte/icons/circle-x';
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
	import SharedIcon from '@lucide/svelte/icons/share-2';
	import BoardIcon from '@lucide/svelte/icons/square-kanban';
	import WikiIcon from '@lucide/svelte/icons/book-open';
	import PeopleIcon from '@lucide/svelte/icons/users';
	import { AutoScroller, Cursor, DragDropManager, PreventSelection } from '@dnd-kit/dom';
	import { DragDropProvider } from '@dnd-kit/svelte';
	import { onDestroy, tick } from 'svelte';
	import { failedLabel } from '#lib/domain/checks.ts';
	import { checks } from '#lib/state/checks.svelte.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { browserUses } from '#lib/state/browser-uses.svelte.ts';
	import { droppedAt, movedTo, pointerSensors, type DragOperation } from '#lib/components/common/drag.ts';
	import DragSource from '#lib/components/common/drag-source.svelte';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import ProjectMenu from '#lib/components/projects/project-menu.svelte';
	import { shell, type ProjectActions } from '#lib/state/shell.svelte.ts';
	import OrganizationSwitcher from '#lib/components/organization/organization-switcher.svelte';
	import TeamComputer from '#lib/components/organization/team-computer.svelte';
	import TerminalMenu from '#lib/components/terminal/terminal-menu.svelte';
	import SidebarResizer from '#lib/components/shell/sidebar-resizer.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { shownIn } from '#lib/domain/focus.ts';
	import { drop, hit, step, type Place } from '#lib/domain/order.ts';
	import { inProject, nameOf } from '#lib/domain/people.ts';
	import { wayLabel } from '#lib/domain/sharing.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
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
	import { t, tm, tn } from '#lib/domain/i18n/index.ts';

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
		onremovecomputer: (computer: Computer) => void;
		onupdate: () => void;
	}

	let { settingsOpen = $bindable(), onnewproject, actions, onaddcomputer, onconnect, onscreen, onremovecomputer, onupdate }: Props = $props();

	const waiting = (p: Project) => p.terminals?.filter(needsYou).length ?? 0;

	const portsOnLabel = (count: number) => tn(count, '{count} port on', '{count} ports on');

	function show(p: Project) {
		settingsOpen = false;
		projects.show(p.id);
	}

	function select(info: Info) {
		settingsOpen = false;
		projects.select(info);
		focusTerminal(info.id);
	}

	/** Without a place to go, dropping changes nothing. */
	let drag = $state.raw<{ id: string; to?: Place; over?: string; after?: boolean }>();
	let list = $state<HTMLElement | null>(null);
	let announcement = $state('');

	/** Whether an event comes from the project itself, not from its other buttons or its terminals. */
	const onProject = (e: Event) => !!(e.target as Element).closest('[data-sidebar=menu-button]');

	async function move(p: Project, to: Place) {
		actions.move(p, to);
		await tick();
		const list = projects.shownSiblings(p.id);
		const now = list.find((q) => q.id === p.id);
		const group = list.filter((q) => q.pinned === now?.pinned);
		if (now) {
			const place = { name: p.name, position: group.indexOf(now) + 1, count: group.length };
			announcement = now.pinned ? t('{name}, pinned, position {position} of {count}', place) : t('{name}, position {position} of {count}', place);
		}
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
		const to = step(projects.shownSiblings(p.id), p.id, by);
		if (to) void moveFocused(p, to);
	}

	// Touch scrolls the list, and a long press opens the menu.
	const sensors = pointerSensors((e) => e.pointerType === 'touch');
	// The list only scrolls close to its top and bottom: the threshold is a part of its height. The acceleration is the
	// most pixels at a time.
	const plugins = [AutoScroller.configure({ threshold: { x: 0, y: 0.05 }, acceleration: 15 }), Cursor, PreventSelection];
	const manager = new DragDropManager();
	onDestroy(() => manager.destroy());

	/** Finds the place for the dragged project. The library only follows the pointer. */
	function aim({ source, position }: DragOperation) {
		if (!source || !list) return;
		const id = String(source.id);
		const { x, y } = position.current;
		const box = list.getBoundingClientRect();
		const rows = Array.from(list.querySelectorAll<HTMLElement>('[data-project]'), (row) => {
			const { top, bottom } = row.getBoundingClientRect();
			return { id: row.dataset.project!, top, bottom };
		});
		const at = x >= box.left && x <= box.right ? hit(rows, y) : undefined;
		const to = at && drop(projects.shownSiblings(id), id, at.over, at.after);
		drag = to ? { id, to, ...at } : { id };
	}

	function release(end: DragOperation, canceled: boolean) {
		if (!canceled) aim(end);
		const dropped = drag;
		drag = undefined;
		const p = dropped && projects.shownSiblings(dropped.id).find((q) => q.id === dropped.id);
		if (p && dropped.to && !canceled) void moveFocused(p, dropped.to);
	}

	const cancel = () => manager.actions.stop({ canceled: true });
</script>

{#snippet rows(list: Project[])}
	{#each list as p, i (p.id)}
		{const ports = $derived(projects.portsOn(p.id))}
		{const using = $derived(browserUses.in(p).map((u) => u.info.name).join(', '))}
		{const people = $derived(inProject(presence.of(p.id), p))}
		{#if !p.pinned && list[i - 1]?.pinned}
			<li role="separator" class="bg-sidebar-border mx-2 my-1 h-px"></li>
		{/if}
		<DragSource id={p.id}>
			{#snippet children({ attach, attachHandle })}
				<Collapsible.Root open class="group/collapsible">
					<Sidebar.MenuItem
						data-project={p.id}
						class={cn(drag?.id === p.id && 'opacity-40')}
						{@attach attach}
						onkeydown={(e) => onkeydown(e, p)}
					>
						{#if drag?.over === p.id}
							<div class={cn('bg-primary pointer-events-none absolute inset-x-0 z-10 h-0.5 rounded-full', drag.after ? '-bottom-px' : '-top-px')}></div>
						{/if}
						<ProjectMenu project={p} actions={{ ...actions, move }}>
							{#snippet trigger({ props })}
								<Sidebar.MenuButton
									{...props}
									{@attach attachHandle}
									class={cn(props.class as string, 'data-open:bg-sidebar-accent pr-14')}
									isActive={!shell.away && p.id === projects.project?.id}
									title={p.path}
									aria-keyshortcuts="Alt+ArrowUp Alt+ArrowDown"
									onclick={() => show(p)}
								>
									{#if p.pinned}<PinIcon /><span class="sr-only">{t('Pinned')}</span>{:else}<FolderIcon />{/if}
									<span class="truncate">{p.name}</span>
									{#if settings.muted(p.id)}
										<span class="text-muted-foreground shrink-0" title={t('Notifications muted')}>
											<BellOffIcon class="size-3.5!" /><span class="sr-only">{t('Notifications muted')}</span>
										</span>
									{/if}
									{#if organizations.shared.includes(p.id)}
										<span class="text-muted-foreground shrink-0" title={t('Shared with others')}>
											<SharedIcon class="size-3.5!" /><span class="sr-only">{t('Shared with others')}</span>
										</span>
									{/if}
									{#if using}
										<span class="shrink-0 text-blue-600 dark:text-blue-400" title={t('Browser in use by {names}', { names: using })}>
											<BrowserInUseIcon class="size-3.5!" /><span class="sr-only">{t('Browser in use by {names}', { names: using })}</span>
										</span>
									{/if}
									{#if people.length}
										{const here = $derived(tn(people.length, '{names} is here', '{names} are here', { names: people.map(nameOf).join(', ') }))}
										<span class="text-muted-foreground flex shrink-0 items-center gap-0.5 text-xs" title={here}>
											<PeopleIcon class="size-3.5!" /><span aria-hidden="true">{people.length}</span><span class="sr-only">{here}</span>
										</span>
									{/if}
									{#if ports}
										<span class="text-muted-foreground flex shrink-0 items-center gap-0.5 text-xs" title={portsOnLabel(ports)}>
											<CableIcon class="size-3.5!" /><span aria-hidden="true">{ports}</span><span class="sr-only">{portsOnLabel(ports)}</span>
										</span>
									{/if}
									{#if checks.failedIn(p)}
										{const failed = $derived(failedLabel(checks.failedIn(p)))}
										<span class="text-destructive flex shrink-0 items-center gap-0.5 text-xs" title={failed}>
											<FailedIcon class="size-3.5!" /><span aria-hidden="true">{checks.failedIn(p)}</span><span class="sr-only">{failed}</span>
										</span>
									{/if}
									{#if waiting(p)}
										<span class="ml-auto shrink-0 text-xs text-amber-600 dark:text-amber-400 group-data-[state=open]/collapsible:hidden">{t('{count} waiting', { count: waiting(p) })}</span>
									{/if}
								</Sidebar.MenuButton>
							{/snippet}
						</ProjectMenu>
						<Sidebar.MenuAction class="right-7" aria-label={t('New terminal in {project}', { project: p.name })} title={t('New terminal')} onclick={() => actions.newTerminal(p)}>
							<PlusIcon />
						</Sidebar.MenuAction>
						<Collapsible.Trigger>
							{#snippet child({ props })}
								<Sidebar.MenuAction {...props} aria-label={t('Toggle {name}', { name: p.name })}>
									<ChevronIcon class="transition-transform group-data-[state=open]/collapsible:rotate-90" />
								</Sidebar.MenuAction>
							{/snippet}
						</Collapsible.Trigger>
						<Collapsible.Content>
							<Sidebar.MenuSub class="mr-0 pr-0">
								{#each p.terminals ?? [] as info (info.name)}
									<Sidebar.MenuSubItem>
										<TerminalMenu terminal={info}>
											{#snippet trigger({ props: menu })}
												<Sidebar.MenuSubButton
													{...menu}
													class={cn(menu.class as string, 'data-open:bg-sidebar-accent')}
													size="sm"
													isActive={!shell.away && p.id === projects.project?.id && info.name === projects.current?.name}
												>
													{#snippet child({ props })}
														<button {...props} class={cn(props.class as string, 'w-full')} onclick={() => select(info)}>
															<KindIcon kind={info.kind} named />
															<span class="truncate">{info.name}</span>
															{#if browserUses.of(info.id)}
																<span class="shrink-0 text-blue-600 dark:text-blue-400" title={t('Using the browser')}>
																	<BrowserInUseIcon class="size-3.5!" /><span class="sr-only">{t('Using the browser')}</span>
																</span>
															{/if}
															<span class={cn('ml-auto shrink-0', statusColor(info))}>{statusLabel(info.status)}</span>
														</button>
													{/snippet}
												</Sidebar.MenuSubButton>
											{/snippet}
										</TerminalMenu>
									</Sidebar.MenuSubItem>
								{:else}
									<li class="text-muted-foreground px-2 py-1 text-xs">{t('No terminals yet')}</li>
								{/each}
							</Sidebar.MenuSub>
						</Collapsible.Content>
					</Sidebar.MenuItem>
				</Collapsible.Root>
			{/snippet}
		</DragSource>
	{/each}
{/snippet}

<svelte:window onblur={cancel} oncontextmenucapture={cancel} />

<DragDropProvider {manager} {sensors} {plugins} onDragMove={(e) => aim(movedTo(e))} onDragEnd={(e) => release(droppedAt(e), e.canceled)}>
	<Sidebar.Root>
		<Sidebar.Header class="h-11 flex-row items-center border-b px-3">
			<img src={logo} alt="" class="size-5" />
			<h1 class="text-sm font-medium">FoxTerm</h1>
		</Sidebar.Header>
		<OrganizationSwitcher />
		<!-- Outside of what scrolls, so that it is always there. -->
		<Sidebar.Menu class="border-b p-2">
			<Sidebar.MenuItem>
				<Sidebar.MenuButton isActive={shell.wikiOpen} onclick={() => (shell.wikiOpen = true)}><WikiIcon /> {t('Wiki')}</Sidebar.MenuButton>
			</Sidebar.MenuItem>
			{#if boards.shown}
				<Sidebar.MenuItem>
					<Sidebar.MenuButton isActive={shell.boardOpen} onclick={() => (shell.boardOpen = true)}><BoardIcon /> {t('Board')}</Sidebar.MenuButton>
				</Sidebar.MenuItem>
			{/if}
			{const asking = $derived(bots.asking.length)}
			<Sidebar.MenuItem>
				<Sidebar.MenuButton isActive={shell.botsOpen} onclick={() => (shell.botsOpen = true)}>
					<BotIcon /> {t('Bots')}
					{#if asking}
						<span class="ml-auto rounded-full bg-amber-500/20 px-1.5 text-xs font-medium text-amber-700 tabular-nums dark:text-amber-300" title={tn(asking, '{count} bot needs your permission', '{count} bots need your permission')}>
							<span aria-hidden="true">{asking}</span><span class="sr-only">{tn(asking, '{count} bot needs your permission', '{count} bots need your permission')}</span>
						</span>
					{/if}
				</Sidebar.MenuButton>
			</Sidebar.MenuItem>
		</Sidebar.Menu>
		<!-- Scrolling moves the projects under a pointer that stays where it is. -->
		<Sidebar.Content bind:ref={list} onscroll={() => drag && aim(manager.dragOperation)}>
			<Sidebar.Group>
				<Sidebar.Menu>
					{@render rows(projects.local.filter((p) => projects.shown(p.id)))}
				</Sidebar.Menu>
			</Sidebar.Group>
			{#each projects.computers as c (c.id)}
				{const online = $derived(c.status === Connection.Online)}
				<Sidebar.Group data-computer={c.name} role="group" aria-label={t('Computer {computer}', { computer: c.name })} class="border-t">
					<div class="flex items-center gap-1 pl-2 text-xs">
						<LaptopIcon class="text-muted-foreground size-3.5 shrink-0" />
						<h2 class="min-w-0 truncate font-medium" title={c.address}>{c.name}</h2>
						<span class={cn('ml-1 min-w-0 flex-1 truncate', online ? 'text-emerald-600 dark:text-emerald-400' : 'text-muted-foreground')} role="status">
							{connectionLabel(c.status)}
						</span>
						<Button variant="ghost" size="icon-xs" disabled={!online} aria-label={t('Open screen of {computer}', { computer: c.name })} title={t('Open screen')} onclick={() => onscreen(c)}>
							<ScreenIcon />
						</Button>
						<Button variant="ghost" size="icon-xs" disabled={!online} aria-label={t('New project on {computer}', { computer: c.name })} title={t('New project')} onclick={() => onnewproject(c)}>
							<PlusIcon />
						</Button>
						<Button variant="ghost" size="icon-xs" aria-label={t('Remove computer {computer}', { computer: c.name })} title={t('Remove computer')} onclick={() => onremovecomputer(c)}>
							<TrashIcon />
						</Button>
					</div>
					{#if online && c.relayed}<p class="text-muted-foreground px-2 pt-0.5 pl-7 text-xs">{wayLabel(c)}</p>{/if}
					{#if !online && c.message}
						<div class="grid gap-1.5 px-2 pt-1 pb-2 text-xs">
							<p class="text-muted-foreground line-clamp-6 whitespace-pre-line wrap-anywhere" title={tm(c.message)}>{tm(c.message)}</p>
							<div class="flex gap-1.5">
								<Button variant="outline" size="xs" onclick={() => onconnect(c)}>{t('Connect now')}</Button>
							</div>
						</div>
					{/if}
					<Sidebar.Menu class={cn(!online && 'opacity-60')}>
						{@render rows(c.projects ?? [])}
					</Sidebar.Menu>
				</Sidebar.Group>
			{/each}
			{#each projects.team.filter((c) => shownIn(organizations.focus, c)) as c (c.id)}<TeamComputer computer={c} away={shell.away} onshow={show} onselect={select} onnew={actions.newTerminal} />{/each}
		</Sidebar.Content>
		<p class="sr-only" aria-live="polite">{announcement}</p>
		<Sidebar.Footer>
			{#if updates.available}
				<Sidebar.MenuButton onclick={onupdate}><UpdateIcon /> {t('Update to v{version}', { version: updates.available.version })}</Sidebar.MenuButton>
			{/if}
			<Sidebar.MenuButton variant="outline" onclick={() => onnewproject()}><PlusIcon /> {t('New project')}</Sidebar.MenuButton>
			<Sidebar.MenuButton onclick={onaddcomputer}><LaptopIcon /> {t('Add computer')}</Sidebar.MenuButton>
			<Sidebar.MenuButton isActive={settingsOpen} onclick={() => (settingsOpen = true)}><SettingsIcon /> {t('Settings')}</Sidebar.MenuButton>
		</Sidebar.Footer>
		<SidebarResizer />
	</Sidebar.Root>
</DragDropProvider>
