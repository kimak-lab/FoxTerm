<script lang="ts">
	import { RemoteComputersService, WorktreeService, Kind } from '#lib/infra/backend.ts';
	import type { Repos, Project } from '#lib/domain/types.ts';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import Picker from '#lib/components/common/picker.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { agents, permissionModes } from '#lib/state/labels.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { modelsOn } from '#lib/state/catalog.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { focusTerminal } from '#lib/state/terminal.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const computer = projects.computerOf(project.id);
	/** The settings of another member are theirs. A terminal there starts with the defaults of its CLI. */
	// svelte-ignore state_referenced_locally
	const theirs = !!projects.teamOf(project.id);

	const PLAIN = { model: '', permissionMode: 'default' };
	type Presets = Pick<typeof settings.current, 'kind' | 'claude' | 'codex'>;
	/** What the settings of the computer say a new terminal starts with. Unknown at first for another one. */
	let presets = $state.raw<Presets | undefined>(computer ? (theirs ? { kind: Kind.Claude, claude: PLAIN, codex: PLAIN } : undefined) : settings.current);
	const defaults = (kind: string) => (kind === Kind.Codex ? presets?.codex : presets?.claude) ?? { model: '', permissionMode: 'default' };

	const first = settings.current.kind;
	let kind = $state<string>(first);
	let name = $state('');
	let model = $state(defaults(first).model);
	let permissionMode = $state(defaults(first).permissionMode);
	const models = modelsOn(theirs ? undefined : computer?.id);
	const modes = $derived(theirs ? undefined : permissionModes[kind]);
	let error = $state('');
	let busy = $state(false);

	/** What a new worktree can be made from. Only for projects of this computer. */
	let found = $state.raw<Repos>();
	let inWorktree = $state(false);
	let repo = $state('');
	let branch = $state('');
	const repos = $derived((found?.repos ?? []).map((r) => ({ value: r.path, label: r.name })));
	if (!computer) {
		// svelte-ignore state_referenced_locally
		void WorktreeService.Repos(project.id).then(
			(r) => {
				found = r;
				repo = r.repos?.[0]?.path ?? '';
			},
			// Without it, the terminal opens in the folder of the project as usual.
			() => {}
		);
	}

	function choose(v: string) {
		if (!v) return;
		kind = v;
		// Models and modes differ per CLI.
		({ model, permissionMode } = defaults(v));
	}

	if (computer && !theirs) {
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
			const options = { projectId: project.id, kind: kind as Kind, name, model, permissionMode };
			let t;
			if (inWorktree) {
				t = await WorktreeService.Start({ ...options, cwd: '' }, repo, branch.trim());
				projects.select(t);
			} else {
				t = await projects.start(options);
			}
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
	<Dialog.Content class="max-h-[90vh] overflow-y-auto sm:max-w-md" onCloseAutoFocus={(e) => e.preventDefault()}>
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
							<ToggleGroup.Item {value}><KindIcon kind={value as Kind} /> {agent.label}</ToggleGroup.Item>
						{/each}
						<ToggleGroup.Item value={Kind.Shell}><KindIcon kind={Kind.Shell} /> Shell</ToggleGroup.Item>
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
				{#if repos.length || found?.problem}
					<Field.Field>
						<div class="flex items-center gap-2">
							<Checkbox id="worktree" bind:checked={inWorktree} disabled={!repos.length} aria-describedby="worktree-help" />
							<Field.Label for="worktree">In a new worktree</Field.Label>
						</div>
						<Field.Description id="worktree-help">
							{#if !repos.length}
								{found?.problem}
							{:else}
								A copy of the repository on its own branch, to work without touching your files.
							{/if}
						</Field.Description>
					</Field.Field>
				{/if}
				{#if inWorktree}
					{#if repos.length > 1}
						<Field.Field>
							<Field.Label for="repo">Repository</Field.Label>
							<Select.Root type="single" items={repos} bind:value={repo}>
								<Select.Trigger id="repo" class="w-full"><Select.Value /></Select.Trigger>
								<Select.Content>
									{#each repos as item (item.value)}
										<Select.Item {...item} />
									{/each}
								</Select.Content>
							</Select.Root>
						</Field.Field>
					{/if}
					<Field.Field>
						<Field.Label for="branch">New branch (optional)</Field.Label>
						<Input id="branch" bind:value={branch} maxlength={200} spellcheck="false" placeholder="foxterm/{name || kind}" />
					</Field.Field>
					<ul class="text-muted-foreground list-disc pl-4 text-xs">
						<li>Only committed files are in the new worktree. Hooks and filters of the repository are not run.</li>
						<li>Only the files are separate. Ports, databases, and your login are shared, and the session runs with your account.</li>
						<li>The files panel keeps showing the folder of the project.</li>
					</ul>
				{/if}
				{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Cancel</Button>
				<Button type="submit" disabled={busy || !presets}>Open terminal</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
