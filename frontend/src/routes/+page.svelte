<script lang="ts">
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import CableIcon from '@lucide/svelte/icons/cable';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import GridIcon from '@lucide/svelte/icons/layout-grid';
	import FilesIcon from '@lucide/svelte/icons/panel-right';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import PreviewIcon from '@lucide/svelte/icons/monitor';
	import ScreenIcon from '@lucide/svelte/icons/screen-share';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { Clipboard, Events } from '@wailsio/runtime';
	import { flushSync, tick } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { RemoteComputersService, SessionService } from '../../bindings/foxterm';
	import AddComputer from '#lib/components/add-computer.svelte';
	import BrowserPanel from '#lib/components/browser-panel.svelte';
	import ChangeFolder from '#lib/components/change-folder.svelte';
	import Confirm, { type Question } from '#lib/components/confirm.svelte';
	import FilesPanel from '#lib/components/files-panel.svelte';
	import NewProject from '#lib/components/new-project.svelte';
	import NewTerminal from '#lib/components/new-terminal.svelte';
	import OpenPage from '#lib/components/open-page.svelte';
	import OpenPort from '#lib/components/open-port.svelte';
	import People from '#lib/components/people.svelte';
	import PersonBadge from '#lib/components/person-badge.svelte';
	import Ports from '#lib/components/ports.svelte';
	import type { ProjectActions } from '#lib/components/project-menu.svelte';
	import ProjectSidebar from '#lib/components/project-sidebar.svelte';
	import RemoveWorktree from '#lib/components/remove-worktree.svelte';
	import RenameProject from '#lib/components/rename-project.svelte';
	import SettingsPage from '#lib/components/settings-page.svelte';
	import TerminalGrid from '#lib/components/terminal-grid.svelte';
	import UpdateDialog from '#lib/components/update-dialog.svelte';
	import Worktrees from '#lib/components/worktrees.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import {
		agentLabel,
		agents,
		Connection,
		connectionLabel,
		errorText,
		Kind,
		projects,
		savedTerminals,
		Status,
		type Computer,
		type Info,
		type Project
	} from '#lib/projects.svelte.ts';
	import { browserPanel } from '#lib/browser-panel.svelte.ts';
	import { browserUses, stopTitle, type TerminalUse } from '#lib/browser-uses.svelte.ts';
	import { filesPanel } from '#lib/files.svelte.ts';
	import { follow } from '#lib/follow.svelte.ts';
	import { followersText } from '#lib/follow.ts';
	import type { LoopbackLink } from '#lib/links.ts';
	import { openTarget, type Target } from '#lib/open.ts';
	import { comments } from '#lib/comments.svelte.ts';
	import { controls } from '#lib/control.svelte.ts';
	import { presence } from '#lib/presence.svelte.ts';
	import { screenSharing } from '#lib/screen-sharing.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';
	import { sidebarWidth } from '#lib/sidebar.svelte.ts';
	import { focusTerminal, restyleTerminals, setPortOpener, setUncover } from '#lib/terminal.ts';
	import { updates } from '#lib/update.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { reporter, visibleTerminals } from '#lib/visible.ts';
	import type { Update } from '../../bindings/foxterm';

	let settingsOpen = $state(false);
	/** The computer to create a project on, "here" for this one. */
	let creatingProject = $state.raw<Computer | 'here'>();
	let addingComputer = $state(false);
	let creatingIn = $state.raw<Project>();
	let renaming = $state.raw<Project>();
	let relocating = $state.raw<Project>();
	/** The project whose worktrees are listed. */
	let worktreesOf = $state.raw<Project>();
	/** The worktree that the user is asked about removing. */
	let removingWorktree = $state<string>();
	/** The project of another computer whose ports are shown. */
	let portsOf = $state<string>();
	/** The project that a page is opened from. */
	let pageOf = $state.raw<Project>();
	/** A clicked link to a port of another computer, in one of its terminals. */
	let portLink = $state.raw<{ terminalId: string; link: LoopbackLink }>();
	let question = $state.raw<Question>();
	let updating = $state.raw<Update>();
	let error = $state('');

	const project = $derived(projects.project);
	const saved = $derived(savedTerminals(project));
	const computer = $derived(projects.computer);
	const portsProject = $derived(projects.list.find((p) => p.id === portsOf));
	const files = $derived(project && filesPanel.of(project));
	/** Whether the files panel is over the terminals. */
	const filesCover = $derived(!!files?.open && files.maximized);
	/** Whether the files panel or the browser panel is over the terminals. */
	const covered = $derived(filesCover || (browserPanel.open && browserPanel.maximized));
	let filesButton = $state<HTMLButtonElement | null>(null);
	let pageButton = $state<HTMLButtonElement | null>(null);
	let previewButton = $state<HTMLButtonElement | null>(null);
	let peopleButton = $state<HTMLButtonElement | null>(null);
	const followers = $derived(presence.followers());

	$effect(() => projects.connect());
	$effect(() => updates.connect());
	$effect(() => settings.connect());
	$effect(() => browserUses.connect());
	$effect(() => presence.connect());
	$effect(() => controls.connect());
	$effect(() => comments.connect());
	$effect(() => screenSharing.connect());
	$effect(() => follow.connect(() => peopleButton?.focus()));
	$effect(() => restyleTerminals());
	$effect(() => setPortOpener((terminalId, link) => (portLink = { terminalId, link })));
	// What asks for a terminal, such as the sidebar, gets it back from under the files panel.
	$effect(() =>
		setUncover(() => {
			if (!covered) return;
			if (files) files.maximized = false;
			browserPanel.maximized = false;
			flushSync();
		})
	);

	// The app needs to know what the user can see, to tell them only about the rest.
	const onScreen = new SvelteSet<string>();
	const report = reporter((ids) => SessionService.SetShown(ids));
	const shown = $derived(visibleTerminals({ settingsOpen, covered, terminals: projects.terminals, maximized: projects.maximized, onScreen }));
	$effect(() => report(shown));
	// Others who are connected see where the user is, with the terminal that receives typing if it can be seen.
	$effect(() => {
		const current = projects.current?.id ?? '';
		const terminal = shown.includes(current) ? current : '';
		// How far it is scrolled up is only sent while someone follows.
		const scroll = terminal && presence.followedAt(terminal) ? follow.offsetOf(terminal) : 0;
		presence.report(settingsOpen ? '' : (project?.id ?? ''), terminal, scroll);
	});

	// The user has clicked a notification.
	$effect(() => Events.On('open-terminal', (e: { data: Target }) => void openNotified(e.data)));

	async function openNotified(target: Target) {
		follow.stop();
		const t = openTarget<Info>(target, {
			projects: projects.list,
			closeSettings: () => (settingsOpen = false),
			show: (id) => projects.show(id),
			select: (t) => projects.select(t)
		});
		if (!t) return;
		// As in the sidebar, or what is typed next would still go to the terminal that had the focus.
		focusTerminal(t.id);
		// A grid with many rows scrolls, and focusing does not.
		await tick();
		document.querySelector(`[data-tile="${CSS.escape(t.name)}"]`)?.scrollIntoView({ block: 'nearest' });
	}

	async function toggleFiles() {
		if (!files) return;
		if (!files.open) {
			// It would open under the browser panel.
			browserPanel.maximized = false;
			files.wantsFocus = true;
			files.open = true;
			return;
		}
		files.open = files.maximized = false;
		await tick();
		// Back to the terminal, or to the button if there is none to type in.
		const t = projects.current;
		if (t && t.status !== Status.Saved) focusTerminal(t.id);
		else filesButton?.focus();
	}

	async function toggleBrowser() {
		if (!browserPanel.open) {
			if (files) files.maximized = false;
			browserPanel.start();
			return;
		}
		browserPanel.close();
		await tick();
		// The close button of the panel is gone, and the button in the header is not there without a project.
		previewButton?.focus();
	}

	async function stopBrowser(use: TerminalUse) {
		await browserUses.stop(use);
		// The button goes away with the use.
		pageButton?.focus();
	}

	function newProject(on?: Computer) {
		settingsOpen = false;
		creatingProject = on ?? 'here';
	}

	function newTerminal(p: Project) {
		settingsOpen = false;
		creatingIn = p;
	}

	const update = () => (updating = updates.available ?? undefined);

	/** For actions without a dialog to show an error in. */
	async function attempt(action: () => Promise<unknown>) {
		error = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		}
	}

	async function openAll(p: Project) {
		settingsOpen = false;
		projects.show(p.id);
		await attempt(async () => {
			const results = await Promise.allSettled(savedTerminals(p).map((t) => SessionService.Open(t.id)));
			const failed = results.find((r) => r.status === 'rejected');
			if (failed) throw failed.reason;
		});
	}

	/**
	 * Opens a shell on this computer with the ssh command, because only a terminal can show the
	 * questions of ssh. The user presses Enter.
	 */
	const logIn = (address: string) =>
		attempt(async () => {
			const home = projects.local[0];
			if (!home) throw new Error(`Log in once in a terminal: ssh ${address}`);
			settingsOpen = addingComputer = false;
			const t = await projects.start({ projectId: home.id, kind: Kind.Shell, name: '', model: '', permissionMode: '' });
			await SessionService.Input(t.id, '', `ssh ${address}`, '');
			focusTerminal(t.id);
		});

	function askRemoveComputer(c: Computer) {
		question = {
			title: `Remove computer ${c.name}?`,
			description: `Its terminals keep running there. To take back the approval as well, remove this computer in Settings > Remote access on ${c.name}.`,
			action: 'Remove computer',
			run: () => projects.removeComputer(c.id)
		};
	}

	function askClose(t: Info) {
		// Only worktrees of this computer can be removed from here.
		const worktree = projects.computerOf(t.id) ? undefined : t.worktree?.id;
		question = {
			title: `Close terminal ${t.name}${projects.on(t.id)}?`,
			description:
				t.kind === Kind.Shell
					? 'The shell and the programs in it will be stopped.'
					: `The ${agentLabel(t)} process will be stopped. You can still reopen the conversation with ${agents[t.kind]?.resume}.`,
			action: 'Close terminal',
			option: worktree ? 'Then ask about removing its worktree' : undefined,
			run: async (remove) => {
				await SessionService.Remove(t.id);
				if (remove) removingWorktree = worktree;
			}
		};
	}

	function askRemove(p: Project) {
		question = {
			title: `Remove project ${p.name}${projects.on(p.id)}?`,
			description: 'All its terminals will be closed and their processes stopped. The folder and its contents are not deleted.',
			action: 'Remove project',
			run: () => SessionService.RemoveProject(p.id)
		};
	}

	const actions: ProjectActions = {
		newTerminal,
		openAll,
		move: (p, to) => attempt(() => projects.move(p.id, to)),
		mute: (p, on) => attempt(() => settings.mute(p, on)),
		rename: (p) => (renaming = p),
		changeFolder: (p) => (relocating = p),
		worktrees: (p) => (worktreesOf = p),
		openFolder: (p) => attempt(() => SessionService.OpenProjectFolder(p.id)),
		copyPath: (p) => attempt(() => Clipboard.SetText(p.path)),
		remove: askRemove
	};
</script>

<!-- Always in the header, so that a screen reader announces who starts to follow. It takes no height of its own. -->
{#snippet followedBy()}
	<div class="flex shrink-0 items-center" role="status">
		{#if followers.length}
			<div class="bg-muted/50 flex items-center gap-1 rounded-md border py-0.5 pr-1 pl-1.5 text-xs" title={followersText(followers)}>
				<EyeIcon class="size-3.5 shrink-0" />
				<PersonBadge person={followers[0]} />
				<!-- A narrow window only has room for the badge and the eye. -->
				<span class="max-w-48 truncate pr-1 max-lg:sr-only">{followersText(followers)}</span>
			</div>
		{/if}
	</div>
{/snippet}

<Sidebar.Provider
	class={cn('h-svh', sidebarWidth.dragging && '**:data-[slot=sidebar-container]:transition-none **:data-[slot=sidebar-gap]:transition-none')}
	style="--sidebar-width: {sidebarWidth.css}"
>
	<ProjectSidebar
		bind:settingsOpen
		onnewproject={newProject}
		{actions}
		onaddcomputer={() => (addingComputer = true)}
		onconnect={(c) => attempt(() => RemoteComputersService.Connect(c.id))}
		onscreen={(c) => attempt(() => RemoteComputersService.OpenScreen(c.id))}
		onlogin={(c) => logIn(c.address)}
		onremovecomputer={askRemoveComputer}
		onupdate={update}
	/>
	<Sidebar.Inset class="min-h-0 min-w-0">
		<header class="flex h-11 shrink-0 items-center gap-2 border-b px-2">
			<Sidebar.Trigger />
			{#if screenSharing.now}
				<!-- Wherever the user is in the app. The item of the tray does the same while the window is closed. -->
				<div class="flex min-w-0 shrink-[0.5] items-center gap-1.5 rounded-md border border-blue-500/50 bg-blue-500/10 py-0.5 pr-0.5 pl-2 text-xs" role="status">
					<ScreenIcon class="size-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
					<span class="max-w-72 min-w-8 truncate" title={screenSharing.text}>{screenSharing.text}</span>
					{#if screenSharing.holder}
						<Button variant="outline" size="xs" onclick={() => screenSharing.takeBack()}>Take back control</Button>
					{/if}
					<Button variant="outline" size="xs" aria-label="Stop sharing the {screenSharing.what}" onclick={() => screenSharing.stop()}>Stop</Button>
				</div>
			{/if}
			{#if settingsOpen}
				<h2 class="flex-1 text-sm font-medium">Settings</h2>
				{@render followedBy()}
				<Button variant="ghost" size="icon-sm" aria-label="Close settings" title="Close settings" onclick={() => (settingsOpen = false)}><XIcon /></Button>
			{:else if project}
				<h2 class="truncate text-sm font-medium">{project.name}{#if computer}<span class="text-muted-foreground font-normal">{projects.on(project.id)}</span>{/if}</h2>
				<span class="text-muted-foreground min-w-0 flex-1 truncate text-xs" title={project.path}>{project.path}</span>
				{@render followedBy()}
				<People computer={computer?.id} bind:ref={peopleButton} />
				{#each browserUses.in(project) as use (use.profile)}
					<div class="flex min-w-0 shrink-[0.5] items-center gap-1.5 rounded-md border border-blue-500/50 bg-blue-500/10 py-0.5 pr-0.5 pl-2 text-xs" role="status">
						<BrowserInUseIcon class="size-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
						<span class="max-w-60 min-w-8 truncate" title="Browser in use by {use.info.name}"><span class="max-xl:sr-only">Browser in use by</span> {use.info.name}</span>
						<Button variant="outline" size="xs" aria-label="Stop the browser of {use.info.name}" title={stopTitle} onclick={() => stopBrowser(use)}>Stop</Button>
					</div>
				{/each}
				{#if saved.length > 1}
					<Button variant="outline" size="sm" onclick={() => openAll(project)}><PlayIcon /> Open all ({saved.length})</Button>
				{/if}
				{#if projects.terminals.length > 1}
					<Button variant="ghost" size="sm" title="Even out into two columns" onclick={() => projects.even()}><GridIcon /> <span class="max-lg:sr-only">Tidy up</span></Button>
				{/if}
				{#if computer}
					<Button variant="outline" size="sm" title="Ports of {project.name} on {computer.name}" onclick={() => (portsOf = project.id)}>
						<CableIcon /> <span class="max-lg:sr-only">Ports</span>
					</Button>
				{/if}
				<Button bind:ref={pageButton} variant="outline" size="sm" title="Open a web page of {project.name} in a browser" onclick={() => (pageOf = project)}>
					<GlobeIcon /> <span class="max-lg:sr-only">Open page</span>
				</Button>
				<Button
					bind:ref={previewButton}
					variant="outline"
					size="sm"
					title="{browserPanel.open ? 'Close' : 'Show'} the browser panel beside the terminals"
					aria-pressed={browserPanel.open}
					onclick={toggleBrowser}
				>
					<PreviewIcon /> <span class="max-lg:sr-only">Preview</span>
				</Button>
				<Button
					bind:ref={filesButton}
					variant="outline"
					size="sm"
					title="{files?.open ? 'Close' : 'Show'} the files of {project.name}"
					aria-pressed={files?.open}
					onclick={toggleFiles}
				>
					<FilesIcon /> <span class="max-lg:sr-only">Files</span>
				</Button>
				<Button size="sm" onclick={() => (creatingIn = project)}><PlusIcon /> <span class="max-lg:sr-only">New terminal</span></Button>
				<Button variant="ghost" size="icon-sm" aria-label="Remove project {project.name}" title="Remove project" onclick={() => askRemove(project)}>
					<TrashIcon />
				</Button>
			{/if}
		</header>
		<p class="sr-only" aria-live="polite">{browserUses.announcement}</p>
		<p class="sr-only" aria-live="polite">{follow.active ? `${follow.text}. Press Escape to stop.` : follow.announcement}</p>
		{#if screenSharing.error && !settingsOpen}
			<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{screenSharing.error}</p>
		{/if}
		{#if browserUses.error}
			<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{browserUses.error}</p>
		{/if}
		{#if error}
			<div class="text-destructive bg-destructive/10 flex items-center gap-2 border-b py-1 pr-2 pl-3 text-xs" role="alert">
				<p class="min-w-0 flex-1 wrap-anywhere">{error}</p>
				<Button variant="ghost" size="icon-xs" aria-label="Dismiss error" title="Dismiss" onclick={() => (error = '')}><XIcon /></Button>
			</div>
		{/if}
		<!-- The terminals send no size while the window follows someone, so this row changes none. -->
		{#if follow.active}
			<div data-following class="flex items-center gap-2 border-b border-blue-500 bg-blue-500/10 py-1 pr-2 pl-3 text-xs">
				<p class="min-w-0 flex-1 truncate" title={follow.text}>{follow.text}</p>
				<Button
					variant="outline"
					size="xs"
					aria-label="Stop following {follow.name}"
					onclick={() => {
						follow.stop();
						peopleButton?.focus();
					}}
				>
					Stop
				</Button>
			</div>
		{/if}
		{#if computer && computer.status !== Connection.Online && !settingsOpen}
			<div class="flex items-center gap-2 border-b bg-amber-500/10 py-1 pr-2 pl-3 text-xs" role="status">
				<p class="min-w-0 flex-1">
					{computer.name}: {connectionLabel[computer.status].replace('…', '')}. The terminals keep running there. What you type now is not sent, also not later.
				</p>
				<Button variant="outline" size="xs" onclick={() => attempt(() => RemoteComputersService.Connect(computer.id))}>Connect now</Button>
			</div>
		{/if}
		<div class="min-h-0 flex-1">
			{#if settingsOpen}
				<SettingsPage onupdate={update} />
			{:else}
				<!-- The maximized files panel covers this box, so that the terminals under it keep their size. -->
				<div class="relative h-full">
					<Resizable.PaneGroup direction="horizontal">
						<Resizable.Pane id="terminals" order={0} minSize={25}>
							<div class="isolate h-full" inert={covered}>
								{#if projects.terminals.length}
									<TerminalGrid onclose={askClose} {onScreen} />
								{:else}
									<Empty.Root class="h-full">
										<Empty.Header>
											<Empty.Media variant="icon"><FolderPlusIcon /></Empty.Media>
											<Empty.Title>{project ? 'No terminals yet' : 'No projects yet'}</Empty.Title>
											<Empty.Description>
												{project ? 'Open Claude Code, Codex, or a shell in this project folder.' : 'Choose a folder to get started, or ask your agent to open a session over MCP.'}
											</Empty.Description>
										</Empty.Header>
										<Empty.Content>
											{#if project}
												<Button onclick={() => (creatingIn = project)}>New terminal</Button>
											{:else}
												<Button onclick={() => (creatingProject = 'here')}>New project</Button>
											{/if}
										</Empty.Content>
									</Empty.Root>
								{/if}
							</div>
						</Resizable.Pane>
						{#if browserPanel.open}
							<Resizable.Handle class={cn(covered && 'invisible')} withHandle aria-label="Resize browser panel" />
							<Resizable.Pane
								id="browser"
								order={1}
								defaultSize={browserPanel.width}
								minSize={25}
								maxSize={75}
								onResize={(size) => browserPanel.resizeShare(size)}
							>
								<BrowserPanel {computer} covered={filesCover} onclose={toggleBrowser} />
							</Resizable.Pane>
						{/if}
						{#if project && files?.open}
							<Resizable.Handle class={cn(covered && 'invisible')} withHandle aria-label="Resize files panel" />
							<Resizable.Pane id="files" order={2} defaultSize={filesPanel.width} minSize={25} maxSize={75} onResize={(size) => filesPanel.resize(size)}>
								<FilesPanel {project} {computer} {files} onclose={toggleFiles} />
							</Resizable.Pane>
						{/if}
					</Resizable.PaneGroup>
				</div>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

<!-- A frame around the whole window while it follows someone. It takes no room, so no terminal changes size. -->
{#if follow.active}<div class="pointer-events-none fixed inset-0 z-50 border-3 border-blue-500" aria-hidden="true"></div>{/if}
<!-- Over the page, because a row that comes and goes would resize the terminals. Screen readers are told above. -->
{#if follow.notice}
	<p class="bg-popover pointer-events-none fixed top-12 left-1/2 z-50 w-max max-w-[90%] -translate-x-1/2 rounded-md border px-3 py-1.5 text-xs shadow-md" aria-hidden="true">
		{follow.notice}
	</p>
{/if}

{#if creatingProject}
	<NewProject
		computer={creatingProject === 'here' ? undefined : creatingProject}
		onclose={() => (creatingProject = undefined)}
		oncreated={(p) => {
			projects.show(p.id);
			creatingIn = p;
		}}
	/>
{/if}
{#if addingComputer}
	<AddComputer onclose={() => (addingComputer = false)} onadded={() => (settingsOpen = false)} onlogin={projects.local.length ? logIn : undefined} />
{/if}
{#if creatingIn}<NewTerminal project={creatingIn} onclose={() => (creatingIn = undefined)} />{/if}
{#if renaming}<RenameProject project={renaming} onclose={() => (renaming = undefined)} />{/if}
{#if relocating}<ChangeFolder project={relocating} onclose={() => (relocating = undefined)} />{/if}
{#if worktreesOf}
	<Worktrees
		project={worktreesOf}
		onclose={() => (worktreesOf = undefined)}
		onremove={(id) => {
			worktreesOf = undefined;
			removingWorktree = id;
		}}
	/>
{/if}
{#if removingWorktree}<RemoveWorktree id={removingWorktree} onclose={() => (removingWorktree = undefined)} />{/if}
{#if portsProject}<Ports project={portsProject} onclose={() => (portsOf = undefined)} />{/if}
{#if pageOf}<OpenPage project={pageOf} onclose={() => (pageOf = undefined)} />{/if}
{#if portLink}<OpenPort {...portLink} onclose={() => (portLink = undefined)} />{/if}
{#if updating}<UpdateDialog update={updating} onclose={() => (updating = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
