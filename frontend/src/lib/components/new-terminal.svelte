<script lang="ts">
	import { RemoteComputersService } from '../../../bindings/foxterm';
	import BotIcon from '@lucide/svelte/icons/bot';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import Picker from '#lib/components/picker.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { agents, errorText, Kind, permissionModes, projects, type Project } from '#lib/projects.svelte.ts';
	import { modelsOn } from '#lib/catalog.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';
	import { focusTerminal } from '#lib/terminal.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const computer = projects.computerOf(project.id);

	type Presets = Pick<typeof settings.current, 'kind' | 'claude' | 'codex'>;
	/** What the settings of the computer say a new terminal starts with. Unknown at first for another one. */
	let presets = $state.raw<Presets | undefined>(computer ? undefined : settings.current);
	const defaults = (kind: string) => (kind === Kind.Codex ? presets?.codex : presets?.claude) ?? { model: '', permissionMode: 'default' };

	const first = settings.current.kind;
	let kind = $state<string>(first);
	let name = $state('');
	let model = $state(defaults(first).model);
	let permissionMode = $state(defaults(first).permissionMode);
	const models = modelsOn(computer?.id);
	const modes = $derived(permissionModes[kind]);
	let error = $state('');
	let busy = $state(false);

	function choose(v: string) {
		if (!v) return;
		kind = v;
		// Models and modes differ per CLI.
		({ model, permissionMode } = defaults(v));
	}

	if (computer) {
		void RemoteComputersService.Defaults(computer.id).then(
			(found) => {
				presets = found;
				choose(found.kind || kind);
			},
			(e) => (error = errorText(e))
		);
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			const t = await projects.start({ projectId: project.id, kind: kind as Kind, name, model, permissionMode });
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
				<Dialog.Title>New terminal in {project.name}{projects.on(project.id)}</Dialog.Title>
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
						<Field.Label for="model">Model</Field.Label>
						{#key kind}
							<Picker
								id="model"
								catalog={kind === Kind.Codex ? models.codex : models.claude}
								value={model}
								defaultLabel="{agents[kind as Kind]?.label} default"
								searchLabel="Search models…"
								onselect={(next) => (model = next)}
							/>
						{/key}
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
				<Button type="submit" disabled={busy || !presets}>Open terminal</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
