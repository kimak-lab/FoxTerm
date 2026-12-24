<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as NativeSelect from '#lib/components/ui/native-select/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { errorText, Kind, projects, type Project } from '#lib/projects.svelte.ts';
	import { focusTerminal } from '#lib/terminal.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	let kind = $state<string>(Kind.Claude);
	let name = $state('');
	let model = $state('');
	let permissionMode = $state('manual');
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			const t = await projects.start({ projectId: project.id, kind: kind as Kind, name, model: model.trim(), permissionMode });
			focusTerminal(t.id);
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md" onCloseAutoFocus={(e) => e.preventDefault()}>
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>Terminal baru di {project.name}</Dialog.Title>
				<Dialog.Description class="truncate">{project.path}</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Title>Jenis</Field.Title>
					<ToggleGroup.Root type="single" variant="outline" aria-label="Jenis terminal" bind:value={() => kind, (v) => v && (kind = v)}>
						<ToggleGroup.Item value={Kind.Claude}><BotIcon /> Claude Code</ToggleGroup.Item>
						<ToggleGroup.Item value={Kind.Shell}><TerminalIcon /> Shell</ToggleGroup.Item>
					</ToggleGroup.Root>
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
						placeholder={kind}
					/>
				</Field.Field>
				{#if kind === Kind.Claude}
					<Field.Field>
						<Field.Label for="model">Model (opsional)</Field.Label>
						<Input id="model" bind:value={model} spellcheck="false" placeholder="Bawaan Claude Code" />
					</Field.Field>
					<Field.Field>
						<Field.Label for="mode">Mode izin</Field.Label>
						<NativeSelect.Root id="mode" bind:value={permissionMode} class="w-full">
							<NativeSelect.Option value="manual">Selalu tanya</NativeSelect.Option>
							<NativeSelect.Option value="acceptEdits">Terima edit file otomatis</NativeSelect.Option>
							<NativeSelect.Option value="plan">Rencana saja</NativeSelect.Option>
						</NativeSelect.Root>
					</Field.Field>
				{/if}
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Batal</Button>
				<Button type="submit" disabled={busy}>Buka terminal</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
