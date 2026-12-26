<script lang="ts">
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import CableIcon from '@lucide/svelte/icons/cable';
	import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import GridIcon from '@lucide/svelte/icons/layout-grid';
	import FilesIcon from '@lucide/svelte/icons/panel-right';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { Clipboard, Events } from '@wailsio/runtime';
	import { flushSync, tick } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { RemoteComputersService, SessionService } from '../../bindings/foxterm';
	import AddComputer from '#lib/components/add-computer.svelte';
	import ChangeFolder from '#lib/components/change-folder.svelte';
	import Confirm, { type Question } from '#lib/components/confirm.svelte';
	import FilesPanel from '#lib/components/files-panel.svelte';
	import NewProject from '#lib/components/new-project.svelte';
	import NewTerminal from '#lib/components/new-terminal.svelte';
	import OpenPage from '#lib/components/open-page.svelte';
	import OpenPort from '#lib/components/open-port.svelte';
	import Ports from '#lib/components/ports.svelte';
	import type { ProjectActions } from '#lib/components/project-menu.svelte';
	import ProjectSidebar from '#lib/components/project-sidebar.svelte';
	import RenameProject from '#lib/components/rename-project.svelte';
	import SettingsPage from '#lib/components/settings-page.svelte';
	import TerminalGrid from '#lib/components/terminal-grid.svelte';
	import UpdateDialog from '#lib/components/update-dialog.svelte';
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
	import { browserUses, stopTitle, type TerminalUse } from '#lib/browser-uses.svelte.ts';
	import { filesPanel } from '#lib/files.svelte.ts';
	import type { LoopbackLink } from '#lib/links.ts';
	import { openTarget, type Target } from '#lib/open.ts';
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
	const covered = $derived(!!files?.open && files.maximized);
	let filesButton = $state<HTMLButtonElement | null>(null);
	let pageButton = $state<HTMLButtonElement | null>(null);

	$effect(() => projects.connect());
	$effect(() => updates.connect());
	$effect(() => settings.connect());
	$effect(() => browserUses.connect());
	$effect(() => restyleTerminals());
	$effect(() => setPortOpener((terminalId, link) => (portLink = { terminalId, link })));
	// What asks for a terminal, such as the sidebar, gets it back from under the files panel.
	$effect(() =>
		setUncover(() => {
			if (!covered) return;
			files!.maximized = false;
			flushSync();
		})
	);

	// The app needs to know what the user can see, to tell them only about the rest.
	const onScreen = new SvelteSet<string>();
	const report = reporter((ids) => SessionService.SetShown(ids));
	$effect(() => report(visibleTerminals({ settingsOpen, covered, terminals: projects.terminals, maximized: projects.maximized, onScreen })));

	// The user has clicked a notification.
	$effect(() => Events.On('open-terminal', (e: { data: Target }) => void openNotified(e.data)));

	async function openNotified(target: Target) {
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
		question = {
			title: `Close terminal ${t.name}${projects.on(t.id)}?`,
			description:
				t.kind === Kind.Shell
					? 'The shell and the programs in it will be stopped.'
					: `The ${agentLabel(t)} process will be stopped. You can still reopen the conversation with ${agents[t.kind]?.resume}.`,
			action: 'Close terminal',
			run: () => SessionService.Remove(t.id)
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
		openFolder: (p) => attempt(() => SessionService.OpenProjectFolder(p.id)),
		copyPath: (p) => attempt(() => Clipboard.SetText(p.path)),
		remove: askRemove
	};
</script>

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
		onlogin={(c) => logIn(c.address)}
		onremovecomputer={askRemoveComputer}
		onupdate={update}
	/>
	<Sidebar.Inset class="min-h-0 min-w-0">
		<header class="flex h-11 shrink-0 items-center gap-2 border-b px-2">
			<Sidebar.Trigger />
			{#if settingsOpen}
				<h2 class="flex-1 text-sm font-medium">Settings</h2>
				<Button variant="ghost" size="icon-sm" aria-label="Close settings" title="Close settings" onclick={() => (settingsOpen = false)}><XIcon /></Button>
			{:else if project}
				<h2 class="text-sm font-medium whitespace-nowrap">{project.name}{#if computer}<span class="text-muted-foreground font-normal">{projects.on(project.id)}</span>{/if}</h2>
				<span class="text-muted-foreground min-w-0 flex-1 truncate text-xs" title={project.path}>{project.path}</span>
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
		{#if browserUses.error}
			<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{browserUses.error}</p>
		{/if}
		{#if error}
			<div class="text-destructive bg-destructive/10 flex items-center gap-2 border-b py-1 pr-2 pl-3 text-xs" role="alert">
				<p class="min-w-0 flex-1 wrap-anywhere">{error}</p>
				<Button variant="ghost" size="icon-xs" aria-label="Dismiss error" title="Dismiss" onclick={() => (error = '')}><XIcon /></Button>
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
						{#if project && files?.open}
							<Resizable.Handle class={cn(covered && 'invisible')} withHandle aria-label="Resize files panel" />
							<Resizable.Pane id="files" order={1} defaultSize={filesPanel.width} minSize={25} maxSize={75} onResize={(size) => filesPanel.resize(size)}>
								<FilesPanel {project} {computer} {files} onclose={toggleFiles} />
							</Resizable.Pane>
						{/if}
					</Resizable.PaneGroup>
				</div>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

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
{#if portsProject}<Ports project={portsProject} onclose={() => (portsOf = undefined)} />{/if}
{#if pageOf}<OpenPage project={pageOf} onclose={() => (pageOf = undefined)} />{/if}
{#if portLink}<OpenPort {...portLink} onclose={() => (portLink = undefined)} />{/if}
{#if updating}<UpdateDialog update={updating} onclose={() => (updating = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
