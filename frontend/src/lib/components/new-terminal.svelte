<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { agents, errorText, Kind, projects, type Project } from '#lib/projects.svelte.ts';
	import { focusTerminal } from '#lib/terminal.ts';

	const permissionModes: Partial<Record<string, { value: string; label: string }[]>> = {
		[Kind.Claude]: [
			{ value: 'manual', label: 'Always ask' },
			{ value: 'acceptEdits', label: 'Accept file edits automatically' },
			{ value: 'plan', label: 'Plan only' },
			{ value: 'auto', label: 'Auto, checked by a classifier' }
		],
		// Codex runs commands inside its sandbox without asking.
		[Kind.Codex]: [
			{ value: 'manual', label: 'Read only, ask for the rest' },
			{ value: 'acceptEdits', label: 'Edit and run in this folder, ask for the rest' },
			{ value: 'auto', label: 'Auto, checked by a classifier' }
		]
	};

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	let kind = $state<string>(Kind.Claude);
	let name = $state('');
	let model = $state('');
	let permissionMode = $state('manual');
	const modes = $derived(permissionModes[kind]);
	let error = $state('');
	let busy = $state(false);

	function choose(v: string) {
		if (!v) return;
		kind = v;
		// Models and modes differ per CLI.
		model = '';
		permissionMode = 'manual';
	}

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
				<Dialog.Title>New terminal in {project.name}</Dialog.Title>
				<Dialog.Description class="truncate">{project.path}</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Title>Type</Field.Title>
					<ToggleGroup.Root type="single" variant="outline" aria-label="Terminal type" bind:value={() => kind, choose}>
						{#each Object.entries(agents) as [value, agent] (value)}
							<ToggleGroup.Item {value}><BotIcon /> {agent.label}</ToggleGroup.Item>
						{/each}
						<ToggleGroup.Item value={Kind.Shell}><TerminalIcon /> Shell</ToggleGroup.Item>
					</ToggleGroup.Root>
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
						placeholder={kind}
					/>
				</Field.Field>
				{#if modes}
					<Field.Field>
						<Field.Label for="model">Model (optional)</Field.Label>
						<Input id="model" bind:value={model} spellcheck="false" placeholder="{agents[kind as Kind]?.label} default" />
					</Field.Field>
					<Field.Field>
						<Field.Label for="mode">Permission mode</Field.Label>
						<Select.Root type="single" items={modes} bind:value={permissionMode}>
							<Select.Trigger id="mode" class="w-full"><Select.Value /></Select.Trigger>
							<Select.Content>
								{#each modes as mode (mode.value)}
									<Select.Item {...mode} />
								{/each}
							</Select.Content>
						</Select.Root>
					</Field.Field>
				{/if}
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Cancel</Button>
				<Button type="submit" disabled={busy}>Open terminal</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
