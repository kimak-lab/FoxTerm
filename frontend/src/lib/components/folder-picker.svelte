<script lang="ts">
	import UpIcon from '@lucide/svelte/icons/corner-left-up';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import { RemoteComputersService } from '../../../bindings/foxterm';
	import type { Folder } from '../../../bindings/foxterm/internal/remote/api';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText, type Computer } from '#lib/projects.svelte.ts';

	interface Props {
		computer: Computer;
		/** The folder to start with, or empty for the home folder. */
		path: string;
		onclose: () => void;
		onchoose: (path: string) => void;
	}

	let { computer, path, onclose, onchoose }: Props = $props();

	let folder = $state.raw<Folder>();
	let error = $state('');
	let list = $state<HTMLElement>();
	let latest = 0;

	async function show(path: string, child = '') {
		const turn = ++latest;
		error = '';
		try {
			const next = await RemoteComputersService.ListFolder(computer.id, path, child);
			if (turn !== latest) return;
			folder = next;
			if (list) list.scrollTop = 0;
		} catch (e) {
			if (turn !== latest) return;
			// What was typed may not exist.
			if (!folder && path) return show('');
			error = errorText(e);
		}
	}

	// The dialog is only open for one computer, and starts once.
	// svelte-ignore state_referenced_locally
	void show(path);
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md">
		<Dialog.Header>
			<Dialog.Title>Choose a folder on {computer.name}</Dialog.Title>
			<Dialog.Description class="wrap-anywhere">{folder ? folder.path : 'Loading…'}</Dialog.Description>
		</Dialog.Header>
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<ul bind:this={list} class="h-72 overflow-y-auto rounded-lg border p-1" aria-label="Folders">
			{#if folder?.parent}
				<li>
					<Button variant="ghost" size="sm" class="w-full justify-start" onclick={() => show(folder!.parent)}><UpIcon /> Up</Button>
				</li>
			{/if}
			{#each folder?.folders ?? [] as name (name)}
				<li>
					<Button variant="ghost" size="sm" class="w-full justify-start" title={name} onclick={() => show(folder!.path, name)}>
						<FolderIcon /> <span class="truncate">{name}</span>
					</Button>
				</li>
			{:else}
				{#if folder}<li class="text-muted-foreground px-2 py-1 text-sm">No folders in here</li>{/if}
			{/each}
			{#if folder?.more}<li class="text-muted-foreground px-2 py-1 text-xs">There are more. Type the path of the folder instead.</li>{/if}
		</ul>
		<Dialog.Footer>
			<Button variant="outline" onclick={onclose}>Cancel</Button>
			<Button disabled={!folder || (folder.path === '/' && computer.os === 'windows')} onclick={() => onchoose(folder!.path)}>Choose this folder</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
