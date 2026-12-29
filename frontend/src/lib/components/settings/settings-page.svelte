<script lang="ts">
	import BellIcon from '@lucide/svelte/icons/bell';
	import BotIcon from '@lucide/svelte/icons/bot';
	import GlobeIcon from '@lucide/svelte/icons/globe';
	import MonitorIcon from '@lucide/svelte/icons/monitor';
	import MoonIcon from '@lucide/svelte/icons/moon';
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import PlugIcon from '@lucide/svelte/icons/plug';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import SunIcon from '@lucide/svelte/icons/sun';
	import UsersIcon from '@lucide/svelte/icons/users';
	import { SettingsService, UpdateService, Theme, Kind } from '#lib/infra/backend.ts';
	import type { Programs, Settings } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { agents, permissionModes } from '#lib/state/labels.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { fonts, models } from '#lib/state/catalog.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { fontFamily } from '#lib/infra/themes.ts';
	import { updates } from '#lib/state/update.svelte.ts';
	import BrowserSettings from '#lib/components/browser/browser-settings.svelte';
	import EditorSettings from '#lib/components/editors/editor-settings.svelte';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import NotificationSettings from '#lib/components/settings/notification-settings.svelte';
	import OrganizationSettings from '#lib/components/organization/organization-settings.svelte';
	import Picker from '#lib/components/common/picker.svelte';
	import RemoteSettings from '#lib/components/remote/remote-settings.svelte';
	import SettingsInput from '#lib/components/settings/settings-input.svelte';

	let { onupdate }: { onupdate: () => void } = $props();

	const groups = $derived([
		{ value: 'general', label: 'General', icon: SettingsIcon },
		{ value: 'terminal', label: 'Terminal', icon: TerminalIcon },
		{ value: 'notifications', label: 'Notifications', icon: BellIcon },
		{ value: 'clis', label: 'AI CLIs', icon: BotIcon },
		{ value: 'mcp', label: 'MCP', icon: PlugIcon },
		{ value: 'browser', label: 'Browser', icon: GlobeIcon },
		{ value: 'remote', label: 'Remote access', icon: LaptopIcon },
		...(organizations.enabled ? [{ value: 'organizations', label: 'Organizations', icon: UsersIcon }] : [])
	]);
	const themes = [
		{ value: Theme.Dark, label: 'Dark', icon: MoonIcon },
		{ value: Theme.Light, label: 'Light', icon: SunIcon },
		{ value: Theme.System, label: 'System', icon: MonitorIcon }
	];
	const agentKinds = [
		{ key: 'claude', label: 'Claude Code', modes: permissionModes[Kind.Claude] ?? [] },
		{ key: 'codex', label: 'Codex', modes: permissionModes[Kind.Codex] ?? [] }
	] as const;

	const current = $derived(settings.current);

	let group = $state('general');
	let width = $state(0);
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

	async function saveProgram(key: keyof Programs, path: string) {
		await settings.save((s) => ({ programs: { ...s.programs, [key]: path } }));
		// Another version can offer other models.
		if (key === 'claude' || key === 'codex') void models[key].reload();
	}

	async function pick(key: keyof Programs) {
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

{#snippet program(key: keyof Programs, label: string)}
	<SettingsInput
		id="{key}-program"
		label="{label} program"
		value={current.programs[key]}
		placeholder={settings.detected[key]}
		description="Leave this empty to let the app find it. A change applies to terminals you open from now on."
		onsave={(path) => saveProgram(key, path)}
	>
		<Button variant="outline" aria-label="Choose the {label} program" onclick={() => pick(key)}>Choose…</Button>
	</SettingsInput>
{/snippet}

<div class="h-full overflow-y-auto" bind:clientWidth={width}>
	<!-- The space left by the sidebar decides, not the width of the window. -->
	<Tabs.Root
		bind:value={group}
		onValueChange={() => (error = '')}
		orientation={width >= 640 ? 'vertical' : 'horizontal'}
		class="mx-auto max-w-4xl gap-8 px-6 py-8"
	>
		<Tabs.List
			variant="line"
			aria-label="Settings"
			class="group-data-vertical/tabs:sticky group-data-vertical/tabs:top-8 group-data-vertical/tabs:w-40 group-data-vertical/tabs:shrink-0 group-data-vertical/tabs:self-start"
		>
			{#each groups as { value, label, icon: Icon } (value)}
				<Tabs.Trigger {value} class="group-data-vertical/tabs:py-1.5"><Icon /> {label}</Tabs.Trigger>
			{/each}
		</Tabs.List>

		<div class="grid min-w-0 max-w-2xl flex-1 gap-6">
			{#if error}<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm" role="alert">{error}</p>{/if}

			<Tabs.Content value="general" class="grid gap-10">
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

				<EditorSettings />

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
			</Tabs.Content>

			<Tabs.Content value="notifications" class="grid gap-6"><NotificationSettings /></Tabs.Content>

			<Tabs.Content value="terminal" class="grid gap-10">
				<Field.Set>
					<Field.Legend>Display</Field.Legend>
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
									<ToggleGroup.Item {value}><KindIcon kind={value as Kind} /> {agent.label}</ToggleGroup.Item>
								{/each}
								<ToggleGroup.Item value={Kind.Shell}><KindIcon kind={Kind.Shell} /> Shell</ToggleGroup.Item>
							</ToggleGroup.Root>
							<Field.Description>What the New terminal dialog starts with.</Field.Description>
						</Field.Field>
						{@render program('shell', 'Shell')}
					</Field.Group>
				</Field.Set>
			</Tabs.Content>

			<Tabs.Content value="clis" class="grid gap-10">
				{#each agentKinds as { key, label, modes } (key)}
					<Field.Set>
						<Field.Legend>{label}</Field.Legend>
						<Field.Group>
							<div class="@container grid gap-3">
								<div class="grid items-start gap-4 @md:grid-cols-2">
									<Field.Field>
										<Field.Label for="{key}-model">Model</Field.Label>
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
										<Field.Label for="{key}-mode">Permission mode</Field.Label>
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
								<Field.Description>What the New terminal dialog starts with, and sessions opened over MCP that name no model or mode.</Field.Description>
							</div>
							{@render program(key, label)}
						</Field.Group>
					</Field.Set>
				{/each}
			</Tabs.Content>

			<Tabs.Content value="mcp" class="grid gap-10">
				<Field.Set>
					<Field.Legend>Agent access</Field.Legend>
					<Field.Description>What agents may do in your terminals over MCP. They cannot change this themselves.</Field.Description>
					<Field.Group>
						<Field.Field orientation="horizontal">
							<Field.Content>
								<Field.Label for="confirm-send">Confirm before sending</Field.Label>
								<Field.Description>
									Ask you before an agent submits a prompt or command. If this is off, it is sent right away. Permission dialogs are always
									yours to answer. This is not for agents on your other computers: you choose what they may do in Remote access.
								</Field.Description>
							</Field.Content>
							<Switch
								id="confirm-send"
								bind:checked={() => current.confirmSend, (confirmSend) => choose(() => ({ confirmSend }))}
							/>
						</Field.Field>
					</Field.Group>
				</Field.Set>
			</Tabs.Content>

			<!-- Only while it is shown, so that each visit looks for browsers and profiles again. -->
			<Tabs.Content value="browser" class="grid gap-10">{#if group === 'browser'}<BrowserSettings />{/if}</Tabs.Content>

			<Tabs.Content value="remote" class="grid gap-10"><RemoteSettings /></Tabs.Content>

			<!-- Only while it is shown: this asks the servers that the user is signed in to. -->
			<Tabs.Content value="organizations" class="grid gap-10">{#if group === 'organizations'}<OrganizationSettings />{/if}</Tabs.Content>
		</div>
	</Tabs.Root>
</div>
