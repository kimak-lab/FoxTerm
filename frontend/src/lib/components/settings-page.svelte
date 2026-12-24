<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import MonitorIcon from '@lucide/svelte/icons/monitor';
	import MoonIcon from '@lucide/svelte/icons/moon';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import SunIcon from '@lucide/svelte/icons/sun';
	import { SettingsService, UpdateService } from '../../../bindings/ai-cli-interactive';
	import { Theme, type Settings } from '../../../bindings/ai-cli-interactive/internal/settings';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { agents, errorText, Kind, permissionModes } from '#lib/projects.svelte.ts';
	import { fonts, models } from '#lib/catalog.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';
	import { fontFamily } from '#lib/terminal.ts';
	import { updates } from '#lib/update.svelte.ts';
	import Picker from './picker.svelte';
	import SettingsInput from './settings-input.svelte';

	let { onupdate }: { onupdate: () => void } = $props();

	const themes = [
		{ value: Theme.Dark, label: 'Dark', icon: MoonIcon },
		{ value: Theme.Light, label: 'Light', icon: SunIcon },
		{ value: Theme.System, label: 'System', icon: MonitorIcon }
	];
	const agentKinds = [
		{ key: 'claude', label: agents[Kind.Claude]?.label, modes: permissionModes[Kind.Claude] ?? [] },
		{ key: 'codex', label: agents[Kind.Codex]?.label, modes: permissionModes[Kind.Codex] ?? [] }
	] as const;
	const programs = [
		{ key: 'claude', label: 'Claude Code' },
		{ key: 'codex', label: 'Codex' },
		{ key: 'shell', label: 'Shell' }
	] as const;

	const current = $derived(settings.current);

	let error = $state('');
	let checking = $state(false);
	let checked = $state('');

	/** For choices, which have no field to show an error in. */
	async function choose(change: (s: Settings) => Partial<Settings>) {
		error = '';
		try {
			await settings.save(change);
		} catch (e) {
			error = errorText(e);
		}
	}

	async function saveProgram(key: (typeof programs)[number]['key'], path: string) {
		await settings.save((s) => ({ programs: { ...s.programs, [key]: path } }));
		// Another version can offer other models.
		if (key !== 'shell') void models[key].reload();
	}

	async function pick(key: (typeof programs)[number]['key']) {
		error = '';
		try {
			const path = await SettingsService.PickProgram(current.programs[key] || settings.detected[key]);
			if (path) await saveProgram(key, path);
		} catch (e) {
			error = errorText(e);
		}
	}

	async function check() {
		checking = true;
		checked = '';
		try {
			if (!(await UpdateService.Check())) checked = 'You have the latest version.';
		} catch (e) {
			checked = `Cannot check for updates: ${errorText(e)}`;
		} finally {
			checking = false;
		}
	}
</script>

<div class="h-full overflow-y-auto">
	<div class="mx-auto grid max-w-2xl gap-10 px-6 py-8">
		{#if error}<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm" role="alert">{error}</p>{/if}

		<Field.Set>
			<Field.Legend>Appearance</Field.Legend>
			<Field.Group>
				<Field.Field>
					<Field.Title>Theme</Field.Title>
					<ToggleGroup.Root
						type="single"
						variant="outline"
						aria-label="Theme"
						bind:value={() => current.theme as string, (theme) => theme && choose(() => ({ theme: theme as Theme }))}
					>
						{#each themes as { value, label, icon: Icon } (value)}
							<ToggleGroup.Item {value}><Icon /> {label}</ToggleGroup.Item>
						{/each}
					</ToggleGroup.Root>
					<Field.Description>Claude Code and Codex have a theme of their own, which you choose inside them.</Field.Description>
				</Field.Field>
			</Field.Group>
		</Field.Set>

		<Field.Set>
			<Field.Legend>Terminal</Field.Legend>
			<Field.Group>
				<Field.Field>
					<Field.Label for="font">Font</Field.Label>
					<Picker
						id="font"
						catalog={fonts}
						value={current.font}
						defaultLabel="Default font"
						searchLabel="Search fonts…"
						onselect={(font) => choose(() => ({ font }))}
					/>
					<Field.Description>The monospace fonts installed on this computer.</Field.Description>
				</Field.Field>
				<SettingsInput
					id="font-size"
					label="Font size"
					numeric
					class="w-28"
					value={current.fontSize}
					description="From 8 to 32 pixels."
					onsave={(n) => settings.save(() => ({ fontSize: Number(n) }))}
				/>
				<div
					class="bg-background overflow-hidden rounded-lg border px-3 py-2 whitespace-pre"
					style:font-family={fontFamily(current.font)}
					style:font-size="{current.fontSize}px"
					role="img"
					aria-label="Font preview"
				>{'~/project $ git status\n0O 1lI {} [] => != "quoted"'}</div>
				<SettingsInput
					id="scrollback"
					label="Scrollback"
					numeric
					class="w-28"
					value={current.scrollback}
					description="Lines kept above the screen, from 1000 to 100000. A lower number also removes older lines from open terminals."
					onsave={(n) => settings.save(() => ({ scrollback: Number(n) }))}
				/>
			</Field.Group>
		</Field.Set>

		<Field.Set>
			<Field.Legend>New terminals</Field.Legend>
			<Field.Description>What the New terminal dialog starts with. Sessions opened over MCP do not use this.</Field.Description>
			<Field.Group>
				<Field.Field>
					<Field.Title>Type</Field.Title>
					<ToggleGroup.Root
						type="single"
						variant="outline"
						aria-label="Default terminal type"
						bind:value={() => current.kind as string, (kind) => kind && choose(() => ({ kind: kind as Kind }))}
					>
						{#each Object.entries(agents) as [value, agent] (value)}
							<ToggleGroup.Item {value}><BotIcon /> {agent.label}</ToggleGroup.Item>
						{/each}
						<ToggleGroup.Item value={Kind.Shell}><TerminalIcon /> Shell</ToggleGroup.Item>
					</ToggleGroup.Root>
				</Field.Field>
				{#each agentKinds as { key, label, modes } (key)}
					<div class="grid items-start gap-4 sm:grid-cols-2">
						<Field.Field>
							<Field.Label for="{key}-model">{label} model</Field.Label>
							<Picker
								id="{key}-model"
								catalog={models[key]}
								value={current[key].model}
								defaultLabel="{label} default"
								searchLabel="Search models…"
								onselect={(model) => choose((s) => ({ [key]: { ...s[key], model } }))}
							/>
						</Field.Field>
						<Field.Field>
							<Field.Label for="{key}-mode">{label} permission mode</Field.Label>
							<Select.Root
								type="single"
								items={modes}
								bind:value={() => current[key].permissionMode,
								(permissionMode) => choose((s) => ({ [key]: { ...s[key], permissionMode } }))}
							>
								<Select.Trigger id="{key}-mode" class="w-full"><Select.Value /></Select.Trigger>
								<Select.Content>
									{#each modes as mode (mode.value)}
										<Select.Item {...mode} />
									{/each}
								</Select.Content>
							</Select.Root>
						</Field.Field>
					</div>
				{/each}
			</Field.Group>
		</Field.Set>

		<Field.Set>
			<Field.Legend>Programs</Field.Legend>
			<Field.Description>Leave a path empty to let the app find the program. Changes apply to terminals you open from now on.</Field.Description>
			<Field.Group>
				{#each programs as { key, label } (key)}
					<SettingsInput
						id="{key}-program"
						{label}
						value={current.programs[key]}
						placeholder={settings.detected[key]}
						onsave={(path) => saveProgram(key, path)}
					>
						<Button variant="outline" aria-label="Choose the {label} program" onclick={() => pick(key)}>Choose…</Button>
					</SettingsInput>
				{/each}
			</Field.Group>
		</Field.Set>

		<Field.Set>
			<Field.Legend>Updates</Field.Legend>
			{#await UpdateService.Info() then info}
				{#if info.updatable}
					<Field.Group>
						<Field.Field orientation="horizontal">
							<Field.Content>
								<Field.Label for="check-updates">Check automatically</Field.Label>
								<Field.Description>When the app opens and every 6 hours. Nothing is installed without asking you.</Field.Description>
							</Field.Content>
							<Switch
								id="check-updates"
								bind:checked={() => current.checkUpdates, (checkUpdates) => choose(() => ({ checkUpdates }))}
							/>
						</Field.Field>
						<div class="flex min-h-8 items-center gap-3">
							<div class="flex-1 text-sm">
								<p>Version {info.version}</p>
								<p class="text-muted-foreground wrap-anywhere" aria-live="polite">
									{updates.available ? `Version ${updates.available.version} is available.` : checked}
								</p>
							</div>
							{#if updates.available}<Button onclick={onupdate}>Update…</Button>{/if}
							<Button variant="outline" disabled={checking} onclick={check}>{checking ? 'Checking…' : 'Check now'}</Button>
						</div>
					</Field.Group>
				{:else}
					<p class="text-muted-foreground text-sm">This is a development build ({info.version}), which never checks for updates.</p>
				{/if}
			{/await}
		</Field.Set>
	</div>
</div>
