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
				<Dialog.Title>Project baru</Dialog.Title>
				<Dialog.Description>Satu project adalah satu folder, berapa pun repo di dalamnya.</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="path">Folder</Field.Label>
					<div class="flex gap-2">
						<Input id="path" bind:value={path} required spellcheck="false" placeholder="/home/anda/proyek" />
						<Button variant="outline" onclick={pick}>Pilih…</Button>
					</div>
				</Field.Field>
				<Field.Field>
					<Field.Label for="name">Nama (opsional)</Field.Label>
					<Input
						id="name"
						bind:value={name}
						maxlength={32}
						pattern="[a-z0-9][a-z0-9\-]*"
						title="Huruf kecil, angka, dan tanda hubung"
						spellcheck="false"
						placeholder="Dari nama folder"
					/>
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Batal</Button>
				<Button type="submit" disabled={busy}>Buat project</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
