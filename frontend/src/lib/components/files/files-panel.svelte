<script lang="ts">
	import LanguageIcon from '@lucide/svelte/icons/braces';
	import FileSearchIcon from '@lucide/svelte/icons/file-search';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import ReloadIcon from '@lucide/svelte/icons/rotate-cw';
	import XIcon from '@lucide/svelte/icons/x';
	import { on } from '#lib/infra/events.ts';
	import { onDestroy, tick, untrack } from 'svelte';
	import { LanguageService, Connection, Status } from '#lib/infra/backend.ts';
	import OpenInButton from '#lib/components/editors/open-in-button.svelte';
	import FileTree from '#lib/components/files/file-tree.svelte';
	import FileViewer from '#lib/components/files/file-viewer.svelte';
	import FindFile from '#lib/components/files/find-file.svelte';
	import LanguageSupport from '#lib/components/files/language-support.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { filesPanel, type ProjectFiles } from '#lib/state/files.svelte.ts';
	import { LanguageStatus } from '#lib/state/language.svelte.ts';
	import { serverFor } from '#lib/domain/lsp.ts';
	import { needsYou } from '#lib/state/labels.ts';
	import type { Computer, Info, Project } from '#lib/domain/types.ts';
	import { wholeProject } from '#lib/domain/editors.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		project: Project;
		/** The computer that has the project, if it is another one. */
		computer?: Computer;
		files: ProjectFiles;
		onclose: () => void;
	}

	let { project, computer, files, onclose }: Props = $props();

	/** Below this width in pixels, the open file is under the tree instead of beside it. */
	const NARROW = 560;

	let section = $state<HTMLElement>();
	let width = $state(0);
	let viewer = $state<FileViewer>();
	/** The project whose files are being searched by name, if any. */
	let findingIn = $state.raw<ProjectFiles>();

	/** Only projects of this computer can have language support. */
	const local = $derived(computer ? '' : files.projectId);
	const language = $derived(local ? new LanguageStatus(local) : undefined);
	const server = $derived(files.file === undefined ? undefined : serverFor(language?.status?.servers, files.file));
	const languageOn = $derived(!!language?.status?.servers?.some((s) => s.allowed));
	let languageButton = $state<HTMLButtonElement | null>(null);
	/** The project whose language support is being asked about, if any. */
	let languageOf = $state.raw<LanguageStatus>();

	// What runs for a project is stopped when its panel is closed. What the user has allowed stays.
	$effect(() => {
		const shown = language;
		if (!shown) return;
		untrack(() => void shown.refresh());
		const off = on('language-changed', (e) => {
			if (e.data.projectId === shown.projectId) void shown.refresh();
		});
		return () => {
			off();
			void LanguageService.Stop(shown.projectId).catch(() => {});
		};
	});

	async function closeLanguage() {
		languageOf = undefined;
		await tick();
		if (document.activeElement === document.body) languageButton?.focus();
	}

	const away = $derived(!!computer && computer.status !== Connection.Online);
	const stale = $derived(files.stale);

	// Go watches what the panel shows of a project of this computer, as long as the panel is there.
	$effect(() => void files.watch());
	onDestroy(() => void filesPanel.watch('', [], []));
	$effect(() => on('files-changed', (e) => files.changed(e.data)));

	/** What was last seen of a project of another computer. */
	let before: { files: ProjectFiles; away: boolean; working: Set<string> } | undefined;

	// Files of another computer are not watched. They are read again when the connection is back, and
	// when a session in the project has finished working. What is opened is read then anyway.
	$effect(() => {
		if (!computer) return;
		const last = before?.files === files ? before : undefined;
		const working = away ? new Set<string>() : stillWorking(project.terminals ?? [], last?.working);
		const finished = [...(last?.working ?? [])].some((id) => !working.has(id));
		before = { files, away, working };
		if (!away && (last?.away || finished)) untrack(() => files.reload());
	});

	/** The terminals that work, and the ones that did and now ask something before they can go on. */
	function stillWorking(terminals: Info[], worked?: Set<string>) {
		return new Set(terminals.filter((t) => t.status === Status.Working || (needsYou(t) && worked?.has(t.id))).map((t) => t.id));
	}

	const tree = () => section?.querySelector<HTMLElement>('[role="tree"]');

	function closeFile() {
		files.file = undefined;
		tree()?.focus();
	}

	function openFound(path: string) {
		files.active = path;
		files.file = path;
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.defaultPrevented) return;
		const command = (e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey;
		// The open file is searched from anywhere in the panel, not only from within it.
		if (command && e.key.toLowerCase() === 'f') {
			if (viewer?.search()) e.preventDefault();
		} else if (command && e.key.toLowerCase() === 'p' && !computer) {
			// Only here: in a terminal, the key is that of the program in it.
			e.preventDefault();
			findingIn = files;
		} else if (e.key === 'Escape') {
			e.preventDefault();
			onclose();
		}
	}
</script>

<!-- Escape closes the panel from anywhere in it. -->
<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section
	bind:this={section}
	aria-label={computer ? t('Files of {project} on {computer}', { project: project.name, computer: computer.name }) : t('Files of {project}', { project: project.name })}
	tabindex="-1"
	class={cn('bg-background flex h-full min-h-0 flex-col outline-hidden', files.maximized && 'absolute inset-0 z-30')}
	{onkeydown}
>
	<Tabs.Root value="files" class="min-h-0 flex-1 gap-0">
		<header class="bg-card flex h-9 shrink-0 items-center gap-1 border-b px-1">
			<Tabs.List aria-label={t('Views of the files panel')}>
				<Tabs.Trigger value="files" class="text-xs">{t('Files')}</Tabs.Trigger>
			</Tabs.List>
			{#if computer}
				<span class="text-muted-foreground min-w-0 truncate text-xs" title={t('The files are on {computer}', { computer: computer.name })}>{t('on {computer}', { computer: computer.name })}</span>
			{/if}
			<div class="ml-auto"></div>
			<!-- Also while the other computer is not connected: the editor has a connection of its own. -->
			<OpenInButton {project} what="project" place={() => wholeProject} />
			{#if computer}
				<!-- Not disabled, which would take the keyboard away when the connection is lost. -->
				<Button
					variant="ghost"
					size="icon-xs"
					class="aria-disabled:opacity-50"
					aria-label={t('Reload files')}
					aria-disabled={away}
					title={away ? t('{computer} is not connected', { computer: computer.name }) : t('Read the files from {computer} again', { computer: computer.name })}
					onclick={() => !away && files.reload()}
				>
					<ReloadIcon />
				</Button>
			{:else}
				<Button variant="ghost" size="icon-xs" aria-label={t('Go to file')} title={t('Go to file (Ctrl+P)')} onclick={() => (findingIn = files)}>
					<FileSearchIcon />
				</Button>
				<Button
					bind:ref={languageButton}
					variant="ghost"
					size="icon-xs"
					class={cn(languageOn && 'text-primary bg-accent')}
					aria-label={languageOn ? t('Language support, on') : t('Language support, off')}
					title={languageOn
						? t('Language support: go to definition, information, and errors (on)')
						: t('Language support: go to definition, information, and errors (off)')}
					onclick={() => (languageOf = language)}
				>
					<LanguageIcon />
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="icon-xs"
				aria-label={files.maximized ? t('Restore files panel') : t('Maximize files panel')}
				title={files.maximized ? t('Back to the terminals') : t('Maximize')}
				onclick={() => (files.maximized = !files.maximized)}
			>
				{#if files.maximized}<MinimizeIcon />{:else}<MaximizeIcon />{/if}
			</Button>
			<Button variant="ghost" size="icon-xs" aria-label={t('Close files panel')} title={t('Close files panel')} onclick={onclose}><XIcon /></Button>
		</header>
		{#if away && computer}
			<p class="shrink-0 border-b bg-amber-500/10 px-2 py-1 text-xs wrap-anywhere" role="status">
				{t('{computer} is not connected. What is shown was read before, and nothing is read until it is connected again.', { computer: computer.name })}
			</p>
		{:else if stale}
			<p class="bg-destructive/10 shrink-0 border-b px-2 py-1 text-xs wrap-anywhere" role="status">
				{t('This is what was read before.')} {stale}
			</p>
		{/if}
		<!-- The tree takes the focus, so its container is not a stop of its own. -->
		<Tabs.Content value="files" class="min-h-0" tabindex={-1}>
			<div class="h-full" bind:clientWidth={width}>
				{#key files}
					<Resizable.PaneGroup direction={width < NARROW ? 'vertical' : 'horizontal'}>
						<Resizable.Pane
							order={0}
							defaultSize={files.file === undefined ? 100 : filesPanel.treeSize}
							minSize={15}
							onResize={(size) => {
								if (files.file !== undefined) filesPanel.treeSize = size;
							}}
						>
							<FileTree {project} {files} label={t('Files of {project}', { project: project.name })} />
						</Resizable.Pane>
						{#if files.file !== undefined}
							<Resizable.Handle withHandle aria-label={t('Resize the file tree')} />
							<Resizable.Pane order={1} defaultSize={100 - filesPanel.treeSize} minSize={25}>
								{#key files.file}
									<FileViewer bind:this={viewer} {project} {files} path={files.file} {server} onclose={closeFile} />
								{/key}
							</Resizable.Pane>
						{/if}
					</Resizable.PaneGroup>
				{/key}
			</div>
		</Tabs.Content>
	</Tabs.Root>
</section>

{#if languageOf && languageOf === language}
	<LanguageSupport {project} language={languageOf} onclose={closeLanguage} />
{/if}

{#if findingIn === files && !computer}
	<FindFile
		projectId={files.projectId}
		projectName={project.name}
		onopen={openFound}
		onclose={() => (findingIn = undefined)}
		focusAfter={tree}
	/>
{/if}
