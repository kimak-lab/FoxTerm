<script lang="ts" module>
	import type { Place } from '#lib/order.ts';
	import type { Project } from '#lib/projects.svelte.ts';

	/** What can be done with any project, not only the one on display. */
	export interface ProjectActions {
		newTerminal: (p: Project) => void;
		openAll: (p: Project) => void;
		move: (p: Project, to: Place) => void;
		/** Turns the notifications of a project off or on again. */
		mute: (p: Project, on: boolean) => void;
		rename: (p: Project) => void;
		changeFolder: (p: Project) => void;
		openFolder: (p: Project) => void;
		/** Shows the git worktrees of a project of this computer. */
		worktrees: (p: Project) => void;
		copyPath: (p: Project) => void;
		remove: (p: Project) => void;
	}
</script>

<script lang="ts">
	import DownIcon from '@lucide/svelte/icons/arrow-down';
	import UpIcon from '@lucide/svelte/icons/arrow-up';
	import BellIcon from '@lucide/svelte/icons/bell';
	import BellOffIcon from '@lucide/svelte/icons/bell-off';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import FolderInputIcon from '@lucide/svelte/icons/folder-input';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import GitBranchIcon from '@lucide/svelte/icons/git-branch';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PinIcon from '@lucide/svelte/icons/pin';
	import UnpinIcon from '@lucide/svelte/icons/pin-off';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import type { Snippet } from 'svelte';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import { step, togglePin } from '#lib/order.ts';
	import { projects, savedTerminals } from '#lib/projects.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';

	interface Props {
		project: Project;
		actions: ProjectActions;
		/** The element that opens the menu. It must be focusable, because it gets the focus back. */
		trigger: Snippet<[{ props: Record<string, unknown> }]>;
	}

	let { project, actions, trigger }: Props = $props();

	const saved = $derived(savedTerminals(project).length);
	const muted = $derived(settings.muted(project.id));
	const siblings = $derived(projects.siblings(project.id));
	const toggled = $derived(togglePin(siblings, project.id));
	const up = $derived(step(siblings, project.id, -1));
	const down = $derived(step(siblings, project.id, 1));

	/** Opens the menu below the element. The webview only sends a contextmenu event for the mouse. */
	function onkeydown(e: KeyboardEvent) {
		if (e.key !== 'ContextMenu' && !(e.key === 'F10' && e.shiftKey)) return;
		e.preventDefault();
		const target = e.currentTarget as HTMLElement;
		const box = target.getBoundingClientRect();
		target.dispatchEvent(
			new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: box.left + 8, clientY: box.bottom })
		);
	}
</script>

<ContextMenu.Root>
	<!-- By default, the trigger is skipped by Tab and does not get the focus back. -->
	<ContextMenu.Trigger tabindex={0} {onkeydown} child={trigger} />
	<!-- On Windows, releasing the Menu key also sends a contextmenu event, to the menu that it has just opened. -->
	<ContextMenu.Content class="min-w-44" aria-label="Project {project.name}" oncontextmenu={(e) => e.preventDefault()}>
		<ContextMenu.Item onSelect={() => actions.newTerminal(project)}><PlusIcon /> New terminal…</ContextMenu.Item>
		<ContextMenu.Item disabled={!saved} onSelect={() => actions.openAll(project)}><PlayIcon /> Open all ({saved})</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => toggled && actions.move(project, toggled)}>
			{#if project.pinned}<UnpinIcon /> Unpin{:else}<PinIcon /> Pin{/if}
		</ContextMenu.Item>
		<ContextMenu.Item disabled={!up} onSelect={() => up && actions.move(project, up)}>
			<UpIcon /> Move up <ContextMenu.Shortcut>Alt+↑</ContextMenu.Shortcut>
		</ContextMenu.Item>
		<ContextMenu.Item disabled={!down} onSelect={() => down && actions.move(project, down)}>
			<DownIcon /> Move down <ContextMenu.Shortcut>Alt+↓</ContextMenu.Shortcut>
		</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => actions.mute(project, !muted)}>
			{#if muted}<BellIcon /> Unmute notifications{:else}<BellOffIcon /> Mute notifications{/if}
		</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => actions.rename(project)}><PencilIcon /> Rename…</ContextMenu.Item>
		<ContextMenu.Item onSelect={() => actions.changeFolder(project)}><FolderInputIcon /> Change folder…</ContextMenu.Item>
		<ContextMenu.Separator />
		{#if !projects.computerOf(project.id)}
			<ContextMenu.Item onSelect={() => actions.openFolder(project)}><FolderOpenIcon /> Open folder</ContextMenu.Item>
			<ContextMenu.Item onSelect={() => actions.worktrees(project)}><GitBranchIcon /> Worktrees…</ContextMenu.Item>
		{/if}
		<ContextMenu.Item onSelect={() => actions.copyPath(project)}><CopyIcon /> Copy path</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item variant="destructive" onSelect={() => actions.remove(project)}><TrashIcon /> Remove project…</ContextMenu.Item>
	</ContextMenu.Content>
</ContextMenu.Root>
