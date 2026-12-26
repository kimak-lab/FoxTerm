<script lang="ts">
	import { Browser } from '#lib/infra/desktop.ts';
	import { tick } from 'svelte';
	import { NotificationService, OtherSessions } from '#lib/infra/backend.ts';
	import type { MutedProject, Notifications } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';

	const GUIDE = 'https://github.com/kimak-lab/FoxTerm/blob/main/docs/notifications.md#two-notifications-for-one-thing';

	const kinds: { key: Exclude<keyof Notifications, 'enabled' | 'details' | 'sound' | 'muted' | 'computers'>; label: string }[] = [
		{ key: 'permission', label: 'needs permission' },
		{ key: 'question', label: 'asks a question' },
		{ key: 'send', label: 'wants to send' },
		{ key: 'finished', label: 'has finished' },
		{ key: 'failed', label: 'has failed' }
	];
	const choices = [
		{ value: OtherSessions.AllSessions, label: 'All sessions' },
		{ value: OtherSessions.AgentSessions, label: 'Only sessions my agents opened' },
		{ value: OtherSessions.NoSessions, label: 'Off' }
	];

	const current = $derived(settings.current.notifications);
	const muted = $derived(current.muted ?? []);
	let mutedList = $state<HTMLUListElement>();
	/** Why notifications cannot be shown, if the app knows of a reason. */
	let problem = $state('');
	/** Why a choice could not be saved. */
	let error = $state('');
	let sending = $state(false);
	let sent = $state('');
	let failed = $state('');

	async function look() {
		try {
			problem = await NotificationService.Problem();
		} catch (e) {
			problem = errorText(e);
		}
	}

	$effect(() => void look());

	async function change(part: Partial<Notifications>) {
		error = sent = failed = '';
		try {
			await settings.save((s) => ({ notifications: { ...s.notifications, ...part } }));
		} catch (e) {
			error = errorText(e);
		}
	}

	async function choose(computer: string, sessions: OtherSessions) {
		error = sent = failed = '';
		try {
			await settings.save((s) => ({
				notifications: { ...s.notifications, computers: { ...s.notifications.computers, [computer]: sessions } }
			}));
		} catch (e) {
			error = errorText(e);
		}
	}

	async function unmute(project: MutedProject, at: number) {
		error = sent = failed = '';
		try {
			await settings.mute(project, false);
		} catch (e) {
			error = errorText(e);
			return;
		}
		// The button is gone with its row, so the focus moves to the one that took its place.
		await tick();
		const buttons = mutedList?.querySelectorAll('button');
		(buttons?.[Math.min(at, buttons.length - 1)] ?? mutedList)?.focus();
	}

	async function test() {
		sending = true;
		sent = failed = '';
		try {
			await NotificationService.SendTest();
			sent = 'Sent a test notification.';
		} catch (e) {
			failed = `Cannot send a test: ${errorText(e)}`;
		} finally {
			sending = false;
		}
		// Sending can find or clear a problem.
		await look();
	}
</script>

{#if error || problem}
	<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm wrap-anywhere" role="alert">
		{error || `Notifications cannot be shown: ${problem}`}
	</p>
{/if}

<Field.Set>
	<Field.Legend>Desktop notifications</Field.Legend>
	<Field.Group>
		<div class="grid gap-2">
			<div class="flex flex-wrap items-center gap-3">
				<Field.Field orientation="horizontal" class="w-auto flex-1">
					<Checkbox id="notifications" bind:checked={() => current.enabled, (enabled) => change({ enabled })} />
					<Field.Label for="notifications">Show desktop notifications</Field.Label>
				</Field.Field>
				<Button variant="outline" disabled={!current.enabled || sending} onclick={test}>{sending ? 'Sending…' : 'Send a test'}</Button>
			</div>
			<p class="text-sm wrap-anywhere empty:hidden {failed ? 'text-destructive' : 'text-muted-foreground'}" aria-live="polite">
				{failed || sent}
			</p>
		</div>

		<Field.Set disabled={!current.enabled}>
			<Field.Legend variant="label">Tell me when a session</Field.Legend>
			<div class="grid gap-3 @xs/field-group:grid-cols-2">
				{#each kinds as { key, label } (key)}
					<Field.Field orientation="horizontal" data-disabled={!current.enabled}>
						<Checkbox
							id="notify-{key}"
							disabled={!current.enabled}
							bind:checked={() => current[key], (on) => change({ [key]: on })}
						/>
						<Field.Label for="notify-{key}">{label}</Field.Label>
					</Field.Field>
				{/each}
			</div>
			<Field.Description>
				You are not told about a terminal that you are looking at. “Has finished” is for turns that take longer than 10 seconds and
				that you sent the prompt of. A question of Codex counts as “needs permission”.
			</Field.Description>
		</Field.Set>

		<div class="grid gap-3">
			<Field.Field orientation="horizontal" data-disabled={!current.enabled}>
				<Checkbox
					id="notify-details"
					aria-describedby="notify-details-risk"
					disabled={!current.enabled}
					bind:checked={() => current.details, (details) => change({ details })}
				/>
				<Field.Content>
					<Field.Label for="notify-details">Show details, such as the command or the answer</Field.Label>
					<Field.Description id="notify-details-risk">
						Others can read them on your screen, also when it is locked, and your system can keep them in its notification history.
					</Field.Description>
				</Field.Content>
			</Field.Field>
			<Field.Field orientation="horizontal" data-disabled={!current.enabled}>
				<Checkbox id="notify-sound" disabled={!current.enabled} bind:checked={() => current.sound, (sound) => change({ sound })} />
				<Field.Label for="notify-sound">Play a sound</Field.Label>
			</Field.Field>
		</div>

		{#if projects.computers.length}
			<Field.Set class="min-w-0" disabled={!current.enabled}>
				<Field.Legend variant="label">Other computers</Field.Legend>
				<div class="grid gap-2">
					{#each projects.computers as computer (computer.id)}
						<Field.Field orientation="responsive" data-disabled={!current.enabled}>
							<Field.Label for="notify-computer-{computer.id}" class="min-w-0 wrap-anywhere">{computer.name}</Field.Label>
							<Select.Root
								type="single"
								items={choices}
								disabled={!current.enabled}
								bind:value={() => current.computers?.[computer.id] ?? OtherSessions.AllSessions,
								(sessions) => choose(computer.id, sessions as OtherSessions)}
							>
								<Select.Trigger id="notify-computer-{computer.id}" class="w-full @md/field-group:w-72">
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									{#each choices as choice (choice.value)}
										<Select.Item {...choice} />
									{/each}
								</Select.Content>
							</Select.Root>
						</Field.Field>
					{/each}
				</div>
				<Field.Description>
					A computer also tells you about its own sessions, if notifications are on there. Your agents’ sessions are the ones that an
					agent has opened there from another of your computers, such as this one.
				</Field.Description>
			</Field.Set>
		{/if}

		<Field.Set class="min-w-0">
			<Field.Legend variant="label">Muted projects</Field.Legend>
			<ul bind:this={mutedList} tabindex="-1" class="grid gap-2 text-sm outline-none">
				{#each muted as project, i (project.id)}
					{const name = $derived(project.name + projects.on(project.id))}
					<li class="flex min-w-0 items-center gap-3">
						<span class="min-w-0 flex-1 truncate" title={name}>
							{project.name}<span class="text-muted-foreground">{projects.on(project.id)}</span>
						</span>
						<Button variant="outline" size="sm" aria-label="Unmute {name}" onclick={() => unmute(project, i)}>Unmute</Button>
					</li>
				{:else}
					<li class="text-muted-foreground">None. You can mute a project in its menu in the sidebar.</li>
				{/each}
			</ul>
		</Field.Set>
	</Field.Group>
</Field.Set>

<p class="text-muted-foreground text-sm">
	Getting two notifications? Your own hooks also run in FoxTerm.
	<button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(GUIDE)}>Learn more</button>
</p>
