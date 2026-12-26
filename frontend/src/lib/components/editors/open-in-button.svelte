<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-down';
	import OpenIcon from '@lucide/svelte/icons/square-arrow-out-up-right';
	import { onMount } from 'svelte';
	import EditorName from '#lib/components/editors/editor-name.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { openLabel, over, type Place } from '#lib/domain/editors.ts';
	import type { Project } from '#lib/domain/types.ts';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';

	interface Props {
		project: Project;
		/** What is opened, for the label: "project" or "file". */
		what: string;
		/** Asked for when an editor is opened, because the line can change until then. */
		place: () => Place;
	}

	let { project, what, place }: Props = $props();

	let open = $state(false);

	const computer = $derived(projects.computerOf(project.id));
	const last = $derived(editors.last(project));
	const label = $derived(last ? openLabel(last, computer?.name) : `Open this ${what} in an editor${over(computer?.name)}`);
	const note = $derived(computer && last?.remoteNote ? `. ${last.remoteNote}` : '');

	onMount(() => void editors.load());
</script>

<div class="flex shrink-0 items-center">
	<!-- Before the user has chosen an editor, both buttons show the list. -->
	<Button
		variant="ghost"
		size="icon-xs"
		aria-label={last ? `${label} (${what})` : label}
		title="{label}{note}"
		onclick={() => (last ? void editors.open(last, project, place()) : (open = true))}
	>
		<OpenIcon />
	</Button>
	<DropdownMenu.Root bind:open onOpenChange={(opened) => opened && void editors.load()}>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="ghost" size="icon-xs" class="w-4" aria-label="Choose an editor for this {what}" title="Open this {what} in…">
					<ChevronIcon class="size-3" />
				</Button>
			{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content align="end" class="w-auto max-w-72 min-w-44">
			{#each editors.installed as editor (editor.id)}
				<DropdownMenu.Item onSelect={() => void editors.open(editor, project, place())}>
					<EditorName {editor} computer={computer?.name} />
				</DropdownMenu.Item>
			{:else}
				<DropdownMenu.Item onSelect={() => editors.choosePrograms()}>No editor was found. Choose one in Settings…</DropdownMenu.Item>
			{/each}
		</DropdownMenu.Content>
	</DropdownMenu.Root>
</div>
