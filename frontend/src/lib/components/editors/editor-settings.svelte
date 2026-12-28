<script lang="ts">
	import { onMount } from 'svelte';
	import SettingsInput from '#lib/components/settings/settings-input.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import type { Computer, Editor } from '#lib/domain/types.ts';
	import { RemoteComputersService, SettingsService } from '#lib/infra/backend.ts';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';

	const chosen = $derived(settings.current.editors);
	const items = $derived(editors.installed.map((e) => ({ value: e.id as string, label: e.name })));

	let error = $state('');

	onMount(() => void editors.load());

	async function choose(id: string) {
		error = '';
		const editor = editors.installed.find((e) => e.id === id);
		if (!editor) return;
		try {
			await settings.save((s) => ({ editors: { ...s.editors, last: { ...s.editors.last, '': editor.id } } }));
		} catch (e) {
			error = errorText(e);
		}
	}

	async function saveProgram(editor: Editor, path: string) {
		await settings.save((s) => ({ editors: { ...s.editors, programs: { ...s.editors.programs, [editor.id]: path } } }));
		await editors.load();
	}

	async function turn(computer: Computer, on: boolean) {
		if (on) return editors.askTurnOn(computer);
		error = '';
		try {
			await RemoteComputersService.SetEditors(computer.id, false);
		} catch (e) {
			error = errorText(e);
		}
	}

	const connected = (computer: Computer) => editors.connections.filter((c) => c.computer === computer.id);
	const time = (at: string) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });

	async function pick(editor: Editor) {
		error = '';
		try {
			const path = await SettingsService.PickProgram(editor.path);
			if (path) await saveProgram(editor, path);
		} catch (e) {
			error = errorText(e);
		}
	}
</script>

<Field.Set>
	<Field.Legend>Editors</Field.Legend>
	<Field.Description>
		The Files panel can open a project, a folder, or a file in one of these. For a project of another computer, the editor connects through FoxTerm.
	</Field.Description>
	{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	<Field.Group>
		{#if items.length}
			<Field.Field>
				<Field.Label for="editor">Editor for projects of this computer</Field.Label>
				<Select.Root type="single" {items} bind:value={() => (chosen.last?.[''] as string) ?? '', (id) => void choose(id)}>
					<Select.Trigger id="editor" class="w-full"><Select.Value placeholder="Ask the first time" /></Select.Trigger>
					<Select.Content>
						{#each items as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
				<Field.Description>It changes to the one that you used last.</Field.Description>
			</Field.Field>
		{/if}
		{#each editors.list as editor (editor.id)}
			{const program = $derived(chosen.programs?.[editor.id] ?? '')}
			<SettingsInput
				id="{editor.id}-program"
				label="{editor.name} program"
				value={program}
				placeholder={editor.path || 'Not found'}
				description={program && !editor.path ? 'This program cannot be run anymore. Choose another one, or leave this empty.' : 'Leave this empty to let the app find it.'}
				onsave={(path) => saveProgram(editor, path)}
			>
				<Button variant="outline" aria-label="Choose the {editor.name} program" onclick={() => pick(editor)}>Choose…</Button>
			</SettingsInput>
		{/each}
		{#each projects.computers as c (c.id)}
			<Field.Field orientation="horizontal">
				<Field.Content>
					<Field.Label for="editors-{c.id}">Editors for projects of {c.name}</Field.Label>
					<Field.Description>
						{#if connected(c).length}
							Connected: {connected(c)
								.map((e) => `${e.editor} since ${time(e.since)}`)
								.join(', ')}
						{:else}
							{c.editors ? 'No editor is connected.' : 'Off. Editors on this computer cannot open its projects.'}
						{/if}
					</Field.Description>
				</Field.Content>
				{#if connected(c).length}
					<Button variant="outline" size="sm" aria-label="Stop the editors on {c.name}" onclick={() => RemoteComputersService.StopEditors(c.id)}>Stop</Button>
				{/if}
				<Switch id="editors-{c.id}" bind:checked={() => c.editors, (on) => void turn(c, on)} />
			</Field.Field>
		{/each}
	</Field.Group>
</Field.Set>
