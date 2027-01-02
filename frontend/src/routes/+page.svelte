<script lang="ts">
	import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
	import { SvelteSet } from 'svelte/reactivity';
	import BoardPage from '#lib/components/board/board-page.svelte';
	import BotsPage from '#lib/components/bots/bots-page.svelte';
	import BrowserPanel from '#lib/components/browser/browser-panel.svelte';
	import FilesPanel from '#lib/components/files/files-panel.svelte';
	import ProjectSidebar from '#lib/components/projects/project-sidebar.svelte';
	import SettingsPage from '#lib/components/settings/settings-page.svelte';
	import AppDialogs from '#lib/components/shell/app-dialogs.svelte';
	import AppHeader from '#lib/components/shell/app-header.svelte';
	import FollowFrame from '#lib/components/shell/follow-frame.svelte';
	import Notices from '#lib/components/shell/notices.svelte';
	import TerminalGrid from '#lib/components/terminal/terminal-grid.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import WikiPage from '#lib/components/wiki/wiki-page.svelte';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { reporter, visibleTerminals } from '#lib/domain/visible.ts';
	import { RemoteComputersService, SessionService } from '#lib/infra/backend.ts';
	import { on } from '#lib/infra/events.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { browserPanel } from '#lib/state/browser-panel.svelte.ts';
	import { browserUses } from '#lib/state/browser-uses.svelte.ts';
	import { checks } from '#lib/state/checks.svelte.ts';
	import { controls } from '#lib/state/control.svelte.ts';
	import { filesPanel } from '#lib/state/files.svelte.ts';
	import { follow } from '#lib/state/follow.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { screenSharing } from '#lib/state/screen-sharing.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { sidebarWidth } from '#lib/state/sidebar.svelte.ts';
	import { restyleTerminals, setLinkAsker, setPortOpener, setUncover } from '#lib/state/terminal.ts';
	import { updates } from '#lib/state/update.svelte.ts';
	import { wikiQuestions } from '#lib/state/wiki-questions.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	const project = $derived(projects.project);
	const computer = $derived(projects.computer);

	/** Whether the user may open terminals in the project on display, which can be one of somebody else. */
	const mayOpen = $derived(!!projects.project && projects.mayType(projects.project.id));

	$effect(() => projects.connect());
	$effect(() => editors.connect());
	$effect(() => updates.connect());
	$effect(() => settings.connect());
	$effect(() => browserUses.connect());
	$effect(() => checks.connect());
	$effect(() => void boards.find());
	$effect(() => bots.connect());
	$effect(() => presence.connect());
	$effect(() => controls.connect());
	$effect(() => screenSharing.connect());
	$effect(() => organizations.connect());
	$effect(() => wikiQuestions.connect());
	$effect(() => follow.connect(() => shell.peopleButton?.focus()));
	$effect(() => restyleTerminals());
	$effect(() =>
		setPortOpener((terminalId, link) => {
			const owner = projects.teamOf(terminalId);
			if (owner) shell.error = t('This address is on {computer}, which shares only its terminals with you.', { computer: owner.name });
			else shell.portLink = { terminalId, link };
		})
	);
	$effect(() => setLinkAsker((url, open) => shell.askLink(url, open)));
	$effect(() => setUncover(() => shell.uncover()));

	// The app needs to know what the user can see, to tell them only about the rest.
	const onScreen = new SvelteSet<string>();
	const report = reporter((ids) => SessionService.SetShown(ids));
	const shownTerminals = $derived(visibleTerminals({ away: shell.away, covered: shell.covered, terminals: projects.terminals, maximized: projects.maximized, onScreen }));
	// A chat counts like a terminal there.
	$effect(() => report(bots.visible && bots.chatId ? [bots.chatId] : shownTerminals));
	// Others who are connected see where the user is, with the terminal that receives typing if it can be seen.
	$effect(() => {
		const current = projects.current?.id ?? '';
		const terminal = shownTerminals.includes(current) ? current : '';
		// How far it is scrolled up is only sent while someone follows.
		const scroll = terminal && presence.followedAt(terminal) ? follow.offsetOf(terminal) : 0;
		presence.report(shell.away ? '' : (project?.id ?? ''), terminal, scroll);
	});

	$effect(() => shell.watchKeys());
	$effect(() => on('session-shown', (e) => void shell.agentShows(e.data)));
	// The user has clicked a notification.
	$effect(() =>
		on('open-terminal', ({ data }) => {
			if (!data.chat) return void shell.openNotified(data);
			follow.stop();
			bots.reveal(data.chat);
		})
	);
</script>

<Sidebar.Provider
	class={cn('h-svh', sidebarWidth.dragging && '**:data-[slot=sidebar-container]:transition-none **:data-[slot=sidebar-gap]:transition-none')}
	style="--sidebar-width: {sidebarWidth.css}"
>
	<ProjectSidebar
		bind:settingsOpen={shell.settingsOpen}
		onnewproject={(c) => shell.newProject(c)}
		actions={shell.actions}
		onaddcomputer={() => (shell.addingComputer = true)}
		onconnect={(c) => shell.attempt(() => RemoteComputersService.Connect(c.id))}
		onscreen={(c) => shell.attempt(() => RemoteComputersService.OpenScreen(c.id))}
		onremovecomputer={(c) => shell.askRemoveComputer(c)}
		onupdate={() => shell.update()}
	/>
	<Sidebar.Inset class="min-h-0 min-w-0">
		<AppHeader />
		<Notices />
		<div class="min-h-0 flex-1">
			{#if shell.settingsOpen}
				<SettingsPage onupdate={() => shell.update()} />
			{:else if shell.wikiOpen}
				<WikiPage />
			{:else if shell.boardOpen}
				<BoardPage />
			{:else if shell.botsOpen}
				<BotsPage />
			{:else}
				<!-- The maximized files panel covers this box, so that the terminals under it keep their size. -->
				<div class="relative h-full">
					<Resizable.PaneGroup direction="horizontal">
						<Resizable.Pane id="terminals" order={0} minSize={25}>
							<div class="isolate h-full" inert={shell.covered}>
								{#if projects.terminals.length}
									<TerminalGrid onclose={(t) => shell.askClose(t)} {onScreen} />
								{:else}
									<Empty.Root class="h-full">
										<Empty.Header>
											<Empty.Media variant="icon"><FolderPlusIcon /></Empty.Media>
											<Empty.Title>{project ? t('No terminals yet') : organizations.focus ? t('No projects in {organization} yet', { organization: organizations.focus.name }) : t('No projects yet')}</Empty.Title>
											<Empty.Description>
												{projects.owner && !mayOpen ? t('What is opened in this project appears here.') : project ? t('Open Claude Code, Codex, or a shell in this project folder.') : t('Choose a folder to get started, or ask your agent to open a session over MCP.')}
											</Empty.Description>
										</Empty.Header>
										<Empty.Content>
											{#if projects.owner && !mayOpen}
												<!-- There is nothing to do but to wait. -->
											{:else if project}
												<Button onclick={() => (shell.creatingIn = project)}>{t('New terminal')}</Button>
											{:else}
												<Button onclick={() => (shell.creatingProject = 'here')}>{t('New project')}</Button>
											{/if}
										</Empty.Content>
									</Empty.Root>
								{/if}
							</div>
						</Resizable.Pane>
						{#if shell.browserOpen}
							<Resizable.Handle class={cn(shell.covered && 'invisible')} withHandle aria-label={t('Resize browser panel')} />
							<Resizable.Pane
								id="browser"
								order={1}
								defaultSize={browserPanel.width}
								minSize={25}
								maxSize={75}
								onResize={(size) => browserPanel.resizeShare(size)}
							>
								<BrowserPanel {computer} covered={shell.filesCover} onclose={() => shell.toggleBrowser()} />
							</Resizable.Pane>
						{/if}
						{#if project && shell.files?.open}
							<Resizable.Handle class={cn(shell.covered && 'invisible')} withHandle aria-label={t('Resize files panel')} />
							<Resizable.Pane id="files" order={2} defaultSize={filesPanel.width} minSize={25} maxSize={75} onResize={(size) => filesPanel.resize(size)}>
								<FilesPanel {project} {computer} files={shell.files} onclose={() => shell.toggleFiles()} />
							</Resizable.Pane>
						{/if}
					</Resizable.PaneGroup>
				</div>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

<FollowFrame />
<AppDialogs />
