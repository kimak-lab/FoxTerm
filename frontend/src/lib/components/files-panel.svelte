<script lang="ts">
	import FileSearchIcon from '@lucide/svelte/icons/file-search';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { Events } from '@wailsio/runtime';
	import { onDestroy } from 'svelte';
	import FileTree from '#lib/components/file-tree.svelte';
	import FileViewer from '#lib/components/file-viewer.svelte';
	import FindFile from '#lib/components/find-file.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { filesPanel, type ProjectFiles } from '#lib/files.svelte.ts';
	import type { Computer, Project } from '#lib/projects.svelte.ts';
	import { cn } from '#lib/utils.js';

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

	// Go watches what the panel shows of a project of this computer, as long as the panel is there.
	$effect(() => {
		if (computer) void filesPanel.watch('', [], []);
		else void files.watch();
	});
	onDestroy(() => void filesPanel.watch('', [], []));
	$effect(() => Events.On('files-changed', (e) => files.changed(e.data)));

	/** Without a tree, the panel itself takes the keyboard when it is opened. */
	const appear = (node: HTMLElement) => {
		if (computer && files.wantsFocus) {
			files.wantsFocus = false;
			node.focus();
		}
	};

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
	aria-label="Files of {project.name}"
	tabindex="-1"
	class={cn('bg-background flex h-full min-h-0 flex-col outline-hidden', files.maximized && 'absolute inset-0 z-30')}
	{onkeydown}
	{@attach appear}
>
	<Tabs.Root value="files" class="min-h-0 flex-1 gap-0">
		<header class="bg-card flex h-9 shrink-0 items-center gap-1 border-b px-1">
			<Tabs.List aria-label="Views of the files panel">
				<Tabs.Trigger value="files" class="text-xs">Files</Tabs.Trigger>
			</Tabs.List>
			<div class="ml-auto"></div>
			{#if !computer}
				<Button variant="ghost" size="icon-xs" aria-label="Go to file" title="Go to file (Ctrl+P)" onclick={() => (findingIn = files)}>
					<FileSearchIcon />
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="icon-xs"
				aria-label={files.maximized ? 'Restore files panel' : 'Maximize files panel'}
				title={files.maximized ? 'Back to the terminals' : 'Maximize'}
				onclick={() => (files.maximized = !files.maximized)}
			>
				{#if files.maximized}<MinimizeIcon />{:else}<MaximizeIcon />{/if}
			</Button>
			<Button variant="ghost" size="icon-xs" aria-label="Close files panel" title="Close files panel" onclick={onclose}><XIcon /></Button>
		</header>
		<!-- The tree takes the focus, so its container is not a stop of its own. -->
		<Tabs.Content value="files" class="min-h-0" tabindex={-1}>
			{#if computer}
				<Empty.Root class="h-full p-3">
					<Empty.Header>
						<Empty.Description>Files of projects on another computer are not available yet.</Empty.Description>
					</Empty.Header>
				</Empty.Root>
			{:else}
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
								<FileTree {files} label="Files of {project.name}" />
							</Resizable.Pane>
							{#if files.file !== undefined}
								<Resizable.Handle withHandle aria-label="Resize the file tree" />
								<Resizable.Pane order={1} defaultSize={100 - filesPanel.treeSize} minSize={25}>
									{#key files.file}
										<FileViewer bind:this={viewer} {files} path={files.file} onclose={closeFile} />
									{/key}
								</Resizable.Pane>
							{/if}
						</Resizable.PaneGroup>
					{/key}
				</div>
			{/if}
		</Tabs.Content>
	</Tabs.Root>
</section>

{#if findingIn === files && !computer}
	<FindFile
		projectId={files.projectId}
		projectName={project.name}
		onopen={openFound}
		onclose={() => (findingIn = undefined)}
		focusAfter={tree}
	/>
{/if}
