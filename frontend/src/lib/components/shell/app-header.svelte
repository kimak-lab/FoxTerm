<script lang="ts">
	import type { ProjectRole } from '#lib/domain/sharing.ts';
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import CableIcon from '@lucide/svelte/icons/cable';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import GridIcon from '@lucide/svelte/icons/layout-grid';
	import FilesIcon from '@lucide/svelte/icons/panel-right';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import PreviewIcon from '@lucide/svelte/icons/monitor';
	import ScreenIcon from '@lucide/svelte/icons/screen-share';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';
	import PersonBadge from '#lib/components/common/person-badge.svelte';
	import People from '#lib/components/remote/people.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { followersText } from '#lib/domain/follow.ts';
	import { browserPanel } from '#lib/state/browser-panel.svelte.ts';
	import { browserUses, stopTitle } from '#lib/state/browser-uses.svelte.ts';
	import { savedTerminals } from '#lib/state/labels.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { screenSharing } from '#lib/state/screen-sharing.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { t, type Key } from '#lib/domain/i18n/index.ts';

	const project = $derived(projects.project);
	const computer = $derived(projects.computer);
	const saved = $derived(savedTerminals(project));
	const owner = $derived(projects.owner);
	const youCan: Record<ProjectRole, Key> = {
		viewer: 'You can only watch.',
		proposer: 'You can watch, and propose in shared drafts.',
		full: 'You have full access to its terminals.'
	};
	const files = $derived(shell.files);
	const followers = $derived(presence.followers());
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

<header class="flex h-11 shrink-0 items-center gap-2 border-b px-2">
	<Sidebar.Trigger />
	{#if screenSharing.now}
		<!-- Wherever the user is in the app. The item of the tray does the same while the window is closed. -->
		<div class="flex min-w-0 shrink-[0.5] items-center gap-1.5 rounded-md border border-blue-500/50 bg-blue-500/10 py-0.5 pr-0.5 pl-2 text-xs" role="status">
			<ScreenIcon class="size-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
			<span class="max-w-72 min-w-8 truncate" title={screenSharing.text}>{screenSharing.text}</span>
			{#if screenSharing.holder}
				<Button variant="outline" size="xs" onclick={() => screenSharing.takeBack()}>{t('Take back control')}</Button>
			{/if}
			<Button
				variant="outline"
				size="xs"
				aria-label={screenSharing.what === 'window' ? t('Stop sharing the window') : t('Stop sharing the screen')}
				onclick={() => screenSharing.stop()}>{t('Stop')}</Button
			>
		</div>
	{/if}
	{#if shell.settingsOpen}
		<h2 class="flex-1 text-sm font-medium">{t('Settings')}</h2>
		{@render followedBy()}
		<Button variant="ghost" size="icon-sm" aria-label={t('Close settings')} title={t('Close settings')} onclick={() => (shell.settingsOpen = false)}><XIcon /></Button>
	{:else if shell.wikiOpen}
		<h2 class="min-w-0 flex-1 truncate text-sm font-medium">{t('Wiki')}{#if wiki.name}<span class="text-muted-foreground font-normal">{` · ${wiki.name}`}</span>{/if}</h2>
		{@render followedBy()}
		<Button variant="ghost" size="icon-sm" aria-label={t('Close the wiki')} title={t('Close the wiki')} onclick={() => (shell.wikiOpen = false)}><XIcon /></Button>
	{:else if shell.boardOpen}
		<h2 class="min-w-0 flex-1 truncate text-sm font-medium">{t('Board')}{#if boards.name}<span class="text-muted-foreground font-normal">{` · ${boards.name}`}</span>{/if}</h2>
		{@render followedBy()}
		<Button variant="ghost" size="icon-sm" aria-label={t('Close the board')} title={t('Close the board')} onclick={() => (shell.boardOpen = false)}><XIcon /></Button>
	{:else if shell.botsOpen}
		<h2 class="min-w-0 flex-1 truncate text-sm font-medium">{t('Bots')}</h2>
		{@render followedBy()}
		<Button variant="ghost" size="icon-sm" aria-label={t('Close the bots')} title={t('Close the bots')} onclick={() => (shell.botsOpen = false)}><XIcon /></Button>
	{:else if project}
		<h2 class="truncate text-sm font-medium">{project.name}{#if computer}<span class="text-muted-foreground font-normal">{projects.on(project.id)}</span>{/if}</h2>
		{#if owner}
			<span class="text-muted-foreground min-w-0 flex-1 truncate text-xs">
				{t('Shared by {person} in {organization}.', { person: owner.person || t('a member'), organization: owner.organization })}
				{t(youCan[projects.roleOf(project.id) ?? 'viewer'])}
			</span>
			<People computer={owner.id} bind:ref={shell.peopleButton} />
		{:else}
		<span class="text-muted-foreground min-w-0 flex-1 truncate text-xs" title={project.path}>{project.path}</span>
		{@render followedBy()}
		<People computer={computer?.id} bind:ref={shell.peopleButton} />
		{#each browserUses.in(project) as use (use.profile)}
			{const inUse = $derived(t('Browser in use by {names}').split('{names}'))}
			<div class="flex min-w-0 shrink-[0.5] items-center gap-1.5 rounded-md border border-blue-500/50 bg-blue-500/10 py-0.5 pr-0.5 pl-2 text-xs" role="status">
				<BrowserInUseIcon class="size-3.5 shrink-0 text-blue-600 dark:text-blue-400" />
				<span class="max-w-60 min-w-8 truncate" title={t('Browser in use by {names}', { names: use.info.name })}><span class="max-xl:sr-only">{inUse[0]}</span>{use.info.name}{inUse[1]}</span>
				<Button variant="outline" size="xs" aria-label={t('Stop the browser of {name}', { name: use.info.name })} title={stopTitle()} onclick={() => shell.stopBrowser(use)}>{t('Stop')}</Button>
			</div>
		{/each}
		{#if saved.length > 1}
			<Button variant="outline" size="sm" onclick={() => shell.openAll(project)}><PlayIcon /> {t('Open all ({count})', { count: saved.length })}</Button>
		{/if}
		{#if projects.terminals.length > 1}
			<Button variant="ghost" size="sm" title={t('Even out into two columns')} onclick={() => projects.even()}><GridIcon /> <span class="max-lg:sr-only">{t('Tidy up')}</span></Button>
		{/if}
		{#if computer}
			<Button variant="outline" size="sm" title={t('Ports of {project} on {computer}', { project: project.name, computer: computer.name })} onclick={() => (shell.portsOf = project.id)}>
				<CableIcon /> <span class="max-lg:sr-only">{t('Ports')}</span>
			</Button>
		{/if}
		<Button bind:ref={shell.pageButton} variant="outline" size="sm" title={t('Open a web page of {project} in a browser', { project: project.name })} onclick={() => (shell.pageOf = project)}>
			<GlobeIcon /> <span class="max-lg:sr-only">{t('Open page')}</span>
		</Button>
		<Button
			bind:ref={shell.previewButton}
			variant="outline"
			size="sm"
			title={browserPanel.open ? t('Close the browser panel beside the terminals') : t('Show the browser panel beside the terminals')}
			aria-pressed={browserPanel.open}
			onclick={() => shell.toggleBrowser()}
		>
			<PreviewIcon /> <span class="max-lg:sr-only">{t('Preview')}</span>
		</Button>
		<Button
			bind:ref={shell.filesButton}
			variant="outline"
			size="sm"
			title={files?.open ? t('Close the files of {project}', { project: project.name }) : t('Show the files of {project}', { project: project.name })}
			aria-pressed={files?.open}
			onclick={() => shell.toggleFiles()}
		>
			<FilesIcon /> <span class="max-lg:sr-only">{t('Files')}</span>
		</Button>
		<Button size="sm" onclick={() => (shell.creatingIn = project)}><PlusIcon /> <span class="max-lg:sr-only">{t('New terminal')}</span></Button>
		<Button variant="ghost" size="icon-sm" aria-label={t('Remove project {project}', { project: project.name })} title={t('Remove project')} onclick={() => shell.askRemove(project)}>
			<TrashIcon />
		</Button>
		{/if}
	{/if}
</header>
