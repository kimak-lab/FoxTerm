<script lang="ts">
	import { SessionService } from '../../../bindings/ai-cli-interactive';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText, type Project } from '#lib/projects.svelte.ts';

	let { onclose, oncreated }: { onclose: () => void; oncreated: (project: Project) => void } = $props();

	let name = $state('');
	let path = $state('');
	let error = $state('');
	let busy = $state(false);

	async function pick() {
		try {
			path = (await SessionService.PickFolder(path)) || path;
		} catch (e) {
			error = errorText(e);
		}
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			const project = await SessionService.CreateProject(name, path.trim());
			onclose();
			oncreated(project);
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md">
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>New project</Dialog.Title>
				<Dialog.Description>A project is one folder, no matter how many repos are inside it.</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="path">Folder</Field.Label>
					<div class="flex gap-2">
						<Input id="path" bind:value={path} required spellcheck="false" placeholder="/home/you/project" />
						<Button variant="outline" onclick={pick}>Choose…</Button>
					</div>
				</Field.Field>
				<Field.Field>
					<Field.Label for="name">Name (optional)</Field.Label>
					<Input
						id="name"
						bind:value={name}
						maxlength={32}
						pattern="[a-z0-9][a-z0-9\-]*"
						title="Lowercase letters, digits, and hyphens"
						spellcheck="false"
						placeholder="From the folder name"
					/>
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Cancel</Button>
				<Button type="submit" disabled={busy}>Create project</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
