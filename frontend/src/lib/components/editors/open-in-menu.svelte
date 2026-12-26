<script lang="ts">
	import OpenIcon from '@lucide/svelte/icons/square-arrow-out-up-right';
	import { onMount } from 'svelte';
	import EditorName from '#lib/components/editors/editor-name.svelte';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import type { Place } from '#lib/domain/editors.ts';
	import type { Project } from '#lib/domain/types.ts';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';

	/** Items for a context menu. With quick, the editor that was used last has one of its own. */
	let { project, place, quick = false }: { project: Project; place: Place; quick?: boolean } = $props();

	const computer = $derived(projects.computerOf(project.id)?.name);
	const last = $derived(quick ? editors.last(project) : undefined);
	const others = $derived(editors.installed.filter((e) => e.id !== last?.id));

	// The menu is only there while it is open.
	onMount(() => void editors.load());
</script>

{#if last}
	<ContextMenu.Item onSelect={() => void editors.open(last, project, place)}><OpenIcon /> <EditorName editor={last} {computer} /></ContextMenu.Item>
{/if}
{#if others.length}
	<ContextMenu.Sub>
		<ContextMenu.SubTrigger><OpenIcon class={last && 'invisible'} /> Open in{last ? ' another editor' : ''}</ContextMenu.SubTrigger>
		<ContextMenu.SubContent class="max-w-72">
			{#each others as editor (editor.id)}
				<ContextMenu.Item onSelect={() => void editors.open(editor, project, place)}><EditorName {editor} {computer} /></ContextMenu.Item>
			{/each}
		</ContextMenu.SubContent>
	</ContextMenu.Sub>
{:else if !last}
	<ContextMenu.Item onSelect={() => editors.choosePrograms()}><OpenIcon /> Choose an editor…</ContextMenu.Item>
{/if}
