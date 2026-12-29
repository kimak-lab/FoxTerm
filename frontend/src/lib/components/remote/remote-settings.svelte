<script lang="ts">
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import { Browser } from '#lib/infra/desktop.ts';
	import { on } from '#lib/infra/events.ts';
	import { RemoteAccessService, AgentMode } from '#lib/infra/backend.ts';
	import type { AccessEvent as Event, ActiveEditor, ActivePort, DeviceInfo, SwitchState } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import AgentAccess from '#lib/components/remote/agent-access.svelte';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import SettingsInput from '#lib/components/settings/settings-input.svelte';
	import ScreenSharing from '#lib/components/screen/screen-sharing.svelte';

	const GUIDE = 'https://github.com/kimak-lab/FoxTerm/blob/main/docs/remote-access.md';

	let access = $state.raw<SwitchState>();
	let error = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	let events = $state.raw<Event[]>();
	/** The device whose agents the user is choosing projects for. */
	let agentsOn = $state<string>();

	const devices = $derived(access?.devices ?? []);
	const agentsDevice = $derived(devices.find((d) => d.id === agentsOn));
	const request = $derived(access?.enrolment?.request);
	const requestId = $derived(request?.id);
	const suggested = $derived(request?.name ?? '');
	// The device suggests a name, and the user can change it. Another request starts over.
	let name = $derived.by(() => (requestId ? suggested : ''));

	// Another request can take the place of the one that the user is about to approve. Then the click
	// must not count.
	const LOOK_FIRST = 1000;
	let looked = $state(false);
	$effect(() => {
		if (!requestId) return;
		looked = false;
		const timer = setTimeout(() => (looked = true), LOOK_FIRST);
		return () => clearTimeout(timer);
	});

	const time = (at: string) => new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
	const date = (at: string) => new Date(at).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });

	let latest = 0;
	async function refresh() {
		const turn = ++latest;
		try {
			const next = await RemoteAccessService.State();
			if (turn === latest) access = next;
		} catch (e) {
			error = errorText(e);
		}
	}

	$effect(() => {
		void refresh();
		// The projects and sessions that agents use are a part of it.
		const offs = [on('remote-access', refresh), on('projects', refresh)];
		return () => offs.forEach((off) => off());
	});

	async function attempt(action: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	const turn = (remoteAccess: boolean) => attempt(() => settings.save(() => ({ remoteAccess })));

	const loadEvents = () => attempt(async () => (events = (await RemoteAccessService.Log()) ?? []));

	function connection(d: DeviceInfo) {
		const list = access?.connections?.filter((c) => c.deviceId === d.id) ?? [];
		if (!list.length) return `Approved on ${date(d.added)}`;
		return `Connected from ${[...new Set(list.map((c) => c.address))].join(', ')} since ${time(list[0].since)}`;
	}

	const portsOf = (d: DeviceInfo) => access?.ports?.filter((p) => p.deviceId === d.id) ?? [];

	const turnOffPort = (p: ActivePort) =>
		attempt(async () => {
			await RemoteAccessService.TurnOffPort(p.deviceId, p.projectId, p.port);
			// The row and its button go away, and the keyboard must not lose its place.
			document.getElementById(`agents-${p.deviceId}`)?.focus();
		});

	const editorsOf = (d: DeviceInfo) => access?.editors?.filter((e) => e.deviceId === d.id) ?? [];
	const editorList = (list: ActiveEditor[]) => list.map((e) => `${e.editor} since ${time(e.since)}`).join(', ');

	function turnEditors(d: DeviceInfo, on: boolean) {
		if (!on) return attempt(() => RemoteAccessService.SetEditors(d.id, false));
		question = {
			title: `Let editors on ${d.name} open projects of this computer?`,
			description:
				'An editor gets a shell here and all files of your user, not only the projects. While one is connected, other programs on that computer, including agents, may be able to use it too.',
			action: 'Allow editors',
			run: () => RemoteAccessService.SetEditors(d.id, true)
		};
	}

	const counted = (n: number, what: string) => `${n || 'no'} ${what}${n === 1 ? '' : 's'}`;

	function agentAccess({ agents: { mode, projects, skipConfirm } }: DeviceInfo) {
		const list = projects ?? [];
		const sessions = list.reduce((n, p) => n + p.sessions, 0);
		const what: Partial<Record<AgentMode, string>> = {
			[AgentMode.AgentsAll]: 'all projects',
			[AgentMode.AgentsChosen]: counted(list.filter((p) => p.allowed).length, 'project')
		};
		return [
			`Agents: ${what[mode] ?? 'off'}`,
			skipConfirm && 'prompts are not confirmed',
			sessions && counted(sessions, 'session'),
			list.some((p) => p.changed) && 'folder changed'
		]
			.filter(Boolean)
			.join(' · ');
	}

	function askRemove(d: DeviceInfo) {
		question = {
			title: `Remove ${d.name}?`,
			description:
				'It is disconnected right away and cannot connect again. What it has already seen or copied cannot be taken back.',
			action: 'Remove device',
			run: () => RemoteAccessService.RemoveDevice(d.id)
		};
	}

	function askReplaceKey() {
		question = {
			title: 'Replace the key of this computer?',
			description:
				'All devices are disconnected and removed. Each of them has to remove this computer and add it again. Do this if someone else may have copied the files of FoxTerm.',
			action: 'Replace key',
			run: () => RemoteAccessService.ReplaceKey()
		};
	}
</script>

{#if error || access?.problem}<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm wrap-anywhere" role="alert">{error || access?.problem}</p>{/if}

<Field.Set>
	<Field.Legend>This computer</Field.Legend>
	<Field.Group>
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="remote-access">Let your other computers connect</Field.Label>
				<Field.Description>
					From your local network or a VPN, on the port below. A computer that you approve can do everything that you can do here: type, answer
					permission dialogs, and open shells. While this is on, closing the window only hides it.
					<button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(GUIDE)}>How to set it up</button>
				</Field.Description>
			</Field.Content>
			<Switch id="remote-access" disabled={busy} bind:checked={() => settings.current.remoteAccess, turn} />
		</Field.Field>
		<SettingsInput
			id="remote-port"
			label="Port"
			numeric
			class="w-28"
			value={settings.current.remotePort}
			description="UDP, and TCP for networks that block UDP. A firewall on this computer must let both in. If you change it, add this computer again on the others, with the new port."
			onsave={(port) => settings.save(() => ({ remotePort: Number(port) }))}
		/>
	</Field.Group>
</Field.Set>

{#if access?.on || devices.length}
	<Field.Set>
		<Field.Legend>Devices</Field.Legend>
		<div class="grid gap-3">
			{#each devices as d (d.id)}
				<div class="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2">
					<LaptopIcon class="text-muted-foreground size-4 shrink-0" />
					<div class="min-w-0 flex-1 basis-48 text-sm">
						<p class="truncate font-medium">{d.name}</p>
						<p class="text-muted-foreground wrap-anywhere">{connection(d)}</p>
						<p class="text-muted-foreground">{agentAccess(d)}</p>
					</div>
					<Button id="agents-{d.id}" variant="outline" size="sm" aria-label="Agents on {d.name}" onclick={() => (agentsOn = d.id)}>Agents…</Button>
					<Button variant="outline" size="sm" aria-label="Remove {d.name}" onclick={() => askRemove(d)}>Remove…</Button>
					<div class="flex basis-full items-center gap-3 border-t pt-2 text-sm">
						<label class="min-w-0 flex-1" for="editors-{d.id}">
							Editors <span class="text-muted-foreground wrap-anywhere">· {editorList(editorsOf(d)) || (d.editors ? 'none is connected' : 'off')}</span>
						</label>
						{#if editorsOf(d).length}
							<Button variant="outline" size="sm" aria-label="Stop the editors on {d.name}" onclick={() => attempt(() => RemoteAccessService.StopEditors(d.id))}>
								Stop
							</Button>
						{/if}
						<Switch id="editors-{d.id}" disabled={busy} bind:checked={() => d.editors, (on) => void turnEditors(d, on)} />
					</div>
					{#if portsOf(d).length}
						<div class="grid basis-full gap-2 border-t pt-2 text-sm">
							<p class="text-muted-foreground wrap-anywhere">
								Ports of this computer that are open on {d.name}. It can turn a port on again after you turn it off.
							</p>
							<ul class="grid gap-2" aria-label="Open ports on {d.name}">
								{#each portsOf(d) as p (`${p.projectId}:${p.port}`)}
									<li class="flex items-center gap-3">
										<p class="min-w-0 flex-1 wrap-anywhere">
											<span class="font-mono">{p.port}</span> · {p.project}
											<span class="text-muted-foreground">· since {time(p.since)}</span>
										</p>
										<Button variant="outline" size="sm" aria-label="Turn off port {p.port} of {p.project} on {d.name}" onclick={() => turnOffPort(p)}>Turn off</Button>
									</li>
								{/each}
							</ul>
						</div>
					{/if}
				</div>
			{:else}
				<p class="text-muted-foreground text-sm">No device can connect yet.</p>
			{/each}

			{#if request}
				<form
					class="grid gap-4 rounded-lg border border-amber-500/70 px-4 py-3"
					onsubmit={(e) => {
						e.preventDefault();
						void attempt(() => RemoteAccessService.Approve(request.id, name));
					}}
				>
					<div role="status" class="grid gap-1 text-sm">
						<p>A device at {request.address} wants to connect. Approve it only if it shows this code:</p>
						<p class="font-mono text-2xl tracking-widest select-text">{request.code}</p>
					</div>
					<Field.Field>
						<Field.Label for="device-name">Name</Field.Label>
						<Input id="device-name" bind:value={name} required maxlength={64} spellcheck="false" autocomplete="off" />
					</Field.Field>
					<div class="flex justify-end gap-2">
						<Button variant="outline" disabled={busy} onclick={() => attempt(() => RemoteAccessService.Refuse(request.id))}>Refuse</Button>
						<Button type="submit" disabled={busy || !looked}>The codes are the same, approve</Button>
					</div>
				</form>
			{:else if access?.enrolment}
				<div class="flex items-center gap-3 rounded-lg border border-dashed px-3 py-2 text-sm" role="status">
					<p class="min-w-0 flex-1">
						On the other computer, choose <strong class="font-medium">Add computer</strong> below the list of projects. This waits until {time(access.enrolment.until)}.
					</p>
					<Button variant="outline" size="sm" onclick={() => attempt(() => RemoteAccessService.CancelAddDevice())}>Cancel</Button>
				</div>
			{:else if access?.on}
				<Button variant="outline" class="justify-self-start" disabled={busy} onclick={() => attempt(() => RemoteAccessService.AddDevice())}>Add a device</Button>
			{/if}
		</div>
	</Field.Set>

	{#if access?.on}<ScreenSharing stopped={access.screenStopped} clipboard={access.screenClipboard} />{/if}

	<Field.Set>
		<Field.Legend>Security</Field.Legend>
		<div class="grid gap-4">
			<div class="flex items-center gap-3">
				<div class="min-w-0 flex-1 text-sm">
					<p>Key of this computer</p>
					<p class="text-muted-foreground">Devices recognize this computer by it.</p>
				</div>
				<Button variant="outline" size="sm" onclick={askReplaceKey}>Replace…</Button>
			</div>
			<Collapsible.Root onOpenChange={(open) => open && loadEvents()}>
				<div class="flex items-center gap-3">
					<div class="min-w-0 flex-1 text-sm">
						<p>Log</p>
						<p class="text-muted-foreground">Who connected, what was opened, and what was refused. Never what was typed or shown.</p>
					</div>
					<Collapsible.Trigger>
						{#snippet child({ props })}<Button {...props} variant="outline" size="sm">Show</Button>{/snippet}
					</Collapsible.Trigger>
				</div>
				<Collapsible.Content class="pt-3">
					<ul class="max-h-80 divide-y overflow-y-auto rounded-lg border text-xs">
						{#each events ?? [] as e, i (i)}
							<li class="px-3 py-1.5 wrap-anywhere">
								<span class="text-muted-foreground">{date(e.time)}</span>
								{e.event}: {e.result}
								{#if e.event.startsWith('guest-')}{e.person}{/if}
								<span class="text-muted-foreground">
									{[e.other && `${e.person} and ${e.other}`, e.device ?? e.deviceId, e.address, e.terminal ? `${e.project}/${e.terminal}` : e.project, e.port && `port ${e.port}`, e.editor]
										.filter(Boolean)
										.join(' · ')}
								</span>
							</li>
						{:else}
							<li class="text-muted-foreground px-3 py-1.5">Nothing yet</li>
						{/each}
					</ul>
				</Collapsible.Content>
			</Collapsible.Root>
		</div>
	</Field.Set>
{/if}

{#if agentsDevice}<AgentAccess device={agentsDevice} {refresh} onclose={() => (agentsOn = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
