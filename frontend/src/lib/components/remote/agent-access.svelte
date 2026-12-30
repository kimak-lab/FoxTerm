<script lang="ts">
	import WarningIcon from '@lucide/svelte/icons/triangle-alert';
	import { RemoteAccessService, AgentMode } from '#lib/infra/backend.ts';
	import type { DeviceInfo } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	interface Props {
		device: DeviceInfo;
		/** Reads the device again. */
		refresh: () => Promise<void>;
		onclose: () => void;
	}

	let { device, refresh, onclose }: Props = $props();

	const uid = $props.id();

	// Later changes are not shown, because the user allows a project in the folder that they saw. The app
	// refuses to save if that is another one by now.
	// svelte-ignore state_referenced_locally
	let projects = $state.raw(device.agents.projects ?? []);
	// svelte-ignore state_referenced_locally
	let mode = $state(device.agents.mode);
	// svelte-ignore state_referenced_locally
	let chosen = $state.raw(mode === AgentMode.AgentsChosen ? projects.filter((p) => p.allowed).map((p) => p.id) : []);
	/** Projects that got another folder while the dialog was open. */
	let moved = $state.raw<string[]>([]);
	// svelte-ignore state_referenced_locally
	let skipConfirm = $state(device.agents.skipConfirm);
	let closeSessions = $state(false);
	let error = $state('');
	let busy = $state(false);

	const usable = (id: string) => mode === AgentMode.AgentsAll || (mode === AgentMode.AgentsChosen && chosen.includes(id));
	const losing = $derived((device.agents.projects ?? []).reduce((n, p) => (usable(p.id) ? n : n + p.sessions), 0));

	const choose = (id: string, on: boolean) => (chosen = on ? [...chosen, id] : chosen.filter((c) => c !== id));

	async function save(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			const allowed = mode === AgentMode.AgentsChosen ? projects.filter((p) => chosen.includes(p.id)).map(({ id, path }) => ({ id, path })) : [];
			await RemoteAccessService.SetAgents(device.id, { mode, projects: allowed, skipConfirm: mode !== AgentMode.AgentsOff && skipConfirm }, closeSessions && losing > 0);
			onclose();
		} catch (e) {
			error = errorText(e);
			await lookAgain();
		} finally {
			busy = false;
		}
	}

	/** Shows the projects as they are now. What is somewhere else has to be chosen again. */
	async function lookAgain() {
		await refresh();
		const before = new Map(projects.map((p) => [p.id, p.path]));
		projects = device.agents.projects ?? [];
		const elsewhere = projects.filter((p) => chosen.includes(p.id) && before.get(p.id) !== p.path).map((p) => p.id);
		moved = [...moved, ...elsewhere];
		chosen = chosen.filter((id) => !elsewhere.includes(id) && projects.some((p) => p.id === id));
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="max-h-[calc(100svh-1rem)] grid-rows-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
		<form onsubmit={save} class="flex min-h-0 flex-col gap-4">
			<Dialog.Header>
				<Dialog.Title class="pr-8 wrap-anywhere">{t('Agents on {name}', { name: device.name })}</Dialog.Title>
				<Dialog.Description class="wrap-anywhere">
					{t('Lets AI agents on {name} open Claude Code and Codex sessions here. They only see sessions they opened. You confirm every prompt, unless you turn that off below, and always answer permission dialogs yourself.', { name: device.name })}
				</Dialog.Description>
			</Dialog.Header>
			<!-- The room around it is for the focus ring. -->
			<div class="-m-1 min-h-20 overflow-y-auto p-1">
				<RadioGroup.Root bind:value={() => mode as string, (value) => (mode = value as AgentMode)} aria-label={t('Projects that agents may use')} class="gap-3">
					<Field.Field orientation="horizontal">
						<RadioGroup.Item id="{uid}-off" value={AgentMode.AgentsOff} />
						<Field.Label for="{uid}-off" class="font-normal">{t('Off')}</Field.Label>
					</Field.Field>
					<div class="grid gap-2">
						<Field.Field orientation="horizontal">
							<RadioGroup.Item id="{uid}-chosen" value={AgentMode.AgentsChosen} />
							<Field.Label for="{uid}-chosen" class="font-normal">{t('Chosen projects (recommended)')}</Field.Label>
						</Field.Field>
						{#if mode === AgentMode.AgentsChosen}
							<ul class="ml-6 max-h-56 divide-y overflow-y-auto rounded-lg border" aria-label={t('Projects')}>
								{#each projects as p (p.id)}
									{const on = $derived(chosen.includes(p.id))}
									<li class="flex items-start gap-2 px-3 py-2">
										<Checkbox id="{uid}-{p.id}" class="mt-0.5" bind:checked={() => on, (value) => choose(p.id, value)} />
										<Field.Label for="{uid}-{p.id}" class="w-full min-w-0 flex-1 flex-col items-start gap-0.5 font-normal">
											<span class="wrap-anywhere">{p.name}</span>
											<span class="text-muted-foreground text-xs wrap-anywhere">{p.path}</span>
											{#if !on && (p.changed || moved.includes(p.id))}
												<span class="text-xs text-amber-600 dark:text-amber-400">{t('Folder changed. Allow again')}</span>
											{/if}
										</Field.Label>
									</li>
								{:else}
									<li class="text-muted-foreground px-3 py-2">{t('There are no projects on this computer yet.')}</li>
								{/each}
							</ul>
						{/if}
					</div>
					<Field.Field orientation="horizontal">
						<RadioGroup.Item id="{uid}-all" value={AgentMode.AgentsAll} />
						<Field.Content>
							<Field.Label for="{uid}-all" class="font-normal">{t('All projects')}</Field.Label>
							<Field.Description>{t('Also ones that are added later, by you or by an agent on this computer.')}</Field.Description>
						</Field.Content>
					</Field.Field>
				</RadioGroup.Root>
			</div>
			{#if mode !== AgentMode.AgentsOff}
				<Field.Field orientation="horizontal">
					<Checkbox id="{uid}-skip" class="mt-0.5" aria-describedby="{uid}-skip-risk" bind:checked={skipConfirm} />
					<Field.Content>
						<Field.Label for="{uid}-skip" class="font-normal">{t('Send their prompts without asking me')}</Field.Label>
						<Field.Description id="{uid}-skip-risk" class="wrap-anywhere">
							{t('Nobody reads a prompt before it runs here, so an agent on {name} that was misled can change files and use up your quota unnoticed. You are still asked if there may be other text in the terminal.', { name: device.name })}
						</Field.Description>
					</Field.Content>
				</Field.Field>
			{/if}
			<p class="flex gap-2 rounded-lg bg-amber-500/10 px-3 py-2">
				<WarningIcon class="mt-0.5 size-4 shrink-0 text-amber-600 dark:text-amber-400" />
				{t('This decides where agents may open sessions, and what they see. It is not a sandbox: a session can reach files outside of its project, as its permission mode allows.')}
			</p>
			{#if losing}
				<Field.Field orientation="horizontal">
					<Checkbox id="{uid}-close" bind:checked={closeSessions} />
					<Field.Label for="{uid}-close" class="font-normal">
						{tn(losing, 'Also close {count} session that agents lose access to', 'Also close {count} sessions that agents lose access to')}
					</Field.Label>
				</Field.Field>
			{/if}
			{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || (mode === AgentMode.AgentsChosen && !chosen.length)}>
					{mode === AgentMode.AgentsAll ? t('Allow all projects') : t('Save')}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
