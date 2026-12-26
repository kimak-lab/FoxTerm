<script lang="ts">
	import { tick } from 'svelte';
	import { BrowserService, SettingsService } from '../../../bindings/foxterm';
	import { Install, Kind, type Profile } from '../../../bindings/foxterm/internal/browser';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import { errorText } from '#lib/projects.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';
	import Confirm, { type Question } from './confirm.svelte';

	const uid = $props.id();

	/** The browser that the user has chosen. Empty means that the app chooses. */
	const chosen = $derived(settings.current.programs.browser);
	const selected = $derived(chosen || settings.detected.browser);
	const choices = $derived(
		!chosen || settings.browsers.some((b) => b.path === chosen)
			? settings.browsers
			: [...settings.browsers, { name: 'Other program', path: chosen, install: Install.Regular, supported: true }]
	);

	/** Why the choice could not be made. */
	let error = $state('');
	/** Why the chosen browser cannot be used. */
	let problem = $state('');
	/** Not set until they have been read. */
	let profiles = $state.raw<Profile[]>();
	/** Why the profiles cannot be shown. */
	let profilesError = $state('');
	let warning = $state('');

	/** The profile that gets a name, without one for a new profile. */
	let naming = $state.raw<{ profile?: Profile }>();
	let name = $state('');
	let nameError = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();

	let list = $state<HTMLUListElement>();
	let newButton = $state<HTMLElement | null>(null);

	async function load() {
		try {
			profiles = (await BrowserService.Profiles()) ?? [];
			profilesError = '';
		} catch (e) {
			profiles = undefined;
			profilesError = errorText(e);
		}
	}

	$effect(() => {
		void load();
		// A browser may have been installed or removed since the app started.
		settings.reload().catch((e) => (error = errorText(e)));
	});

	$effect(() => {
		const path = chosen;
		BrowserService.Check(path).then(
			() => path === chosen && (problem = ''),
			(e) => path === chosen && (problem = errorText(e))
		);
	});

	const save = (browser: string) => settings.save((s) => ({ programs: { ...s.programs, browser } }));

	async function choose(path: string) {
		error = '';
		try {
			await save(path);
		} catch (e) {
			error = errorText(e);
		}
	}

	async function pick() {
		error = '';
		try {
			const path = await SettingsService.PickProgram(selected);
			if (path) await save(path);
		} catch (e) {
			error = errorText(e);
		}
	}

	const unsupported = (install: Install) =>
		`Not supported: the sandbox of ${install === Install.Snap ? 'Snap' : 'Flatpak'} cannot reach the profiles that FoxTerm keeps.`;

	function ask(profile?: Profile) {
		name = profile?.name ?? '';
		nameError = warning = '';
		naming = { profile };
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		nameError = '';
		try {
			const profile = naming?.profile;
			if (profile) await BrowserService.Rename(profile.id, name);
			else await BrowserService.Create(name);
			await load();
			naming = undefined;
		} catch (e) {
			nameError = errorText(e);
		} finally {
			busy = false;
		}
	}

	function askDelete(profile: Profile, at: number) {
		warning = '';
		question = {
			title: `Delete the profile ${profile.name}?`,
			description:
				'All its logins are deleted from this computer, with its cookies, saved passwords, history, bookmarks, and everything else that the browser keeps in it. You have to sign in again on every website. This cannot be undone.',
			action: 'Delete profile',
			run: async () => {
				try {
					warning = await BrowserService.Delete(profile.id);
				} finally {
					await load();
				}
				// The row and its button are gone, so the focus moves to the one that took its place. Not
				// before the dialog has closed, which would take it away again.
				setTimeout(() => {
					const buttons = list?.querySelectorAll<HTMLElement>('[data-delete]');
					(buttons?.[Math.min(at, buttons.length - 1)] ?? newButton)?.focus();
				}, 50);
			}
		};
	}
</script>

{#if error || profilesError || warning}
	<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm wrap-anywhere" role="alert">
		{error || profilesError || warning}
	</p>
{/if}

<Field.Set class="min-w-0">
	<Field.Legend>Browser</Field.Legend>
	<Field.Description>The browser that the profiles below are for. Your own profiles in it are never opened or changed.</Field.Description>
	<Field.Group class="gap-3">
		{#if !selected}
			<p class="text-sm" role="status">
				No supported browser was found. Install Google Chrome or Brave yourself, or choose another program with Other…. FoxTerm
				downloads nothing. Without one, you can still use your default browser, but not with the profiles below.
			</p>
		{/if}
		{#if choices.length}
			<RadioGroup.Root aria-label="Browser" class="gap-3" bind:value={() => selected, choose}>
				{#each choices as browser, i (browser.path)}
					<Field.Field orientation="horizontal" data-disabled={!browser.supported}>
						<RadioGroup.Item
							id="{uid}-{i}"
							value={browser.path}
							disabled={!browser.supported}
							aria-describedby="{uid}-{i}-path"
						/>
						<Field.Content class="min-w-0">
							<Field.Label for="{uid}-{i}">{browser.name}</Field.Label>
							<Field.Description id="{uid}-{i}-path" class="wrap-anywhere">
								{browser.path}
								{#if !browser.supported}<span class="block">{unsupported(browser.install)}</span>{/if}
							</Field.Description>
						</Field.Content>
					</Field.Field>
				{/each}
			</RadioGroup.Root>
		{/if}
		{#if problem}<Field.Error class="wrap-anywhere">{problem}</Field.Error>{/if}
		<Button variant="outline" class="justify-self-start self-start" aria-label="Other browser program…" onclick={pick}>
			Other…
		</Button>
	</Field.Group>
</Field.Set>

{#if profiles}
	<Field.Set class="min-w-0">
		<Field.Legend>Profiles</Field.Legend>
		<Field.Description>Each profile keeps its own logins, cookies, and history, so you sign in once in each.</Field.Description>
		<div class="grid gap-3">
			<ul bind:this={list} class="grid gap-3" aria-label="Profiles">
				{#each profiles as profile, i (profile.id)}
					<li class="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2">
						<div class="min-w-0 flex-1 basis-40 text-sm">
							<p class="font-medium wrap-anywhere">{profile.name}</p>
							<p class="text-muted-foreground">{profile.kind === Kind.ForAgents ? 'For agents' : 'Only you'}</p>
						</div>
						<Button variant="outline" size="sm" aria-label="Rename the profile {profile.name}" onclick={() => ask(profile)}>Rename…</Button>
						<Button
							variant="outline"
							size="sm"
							data-delete
							aria-label="Delete the profile {profile.name}"
							onclick={() => askDelete(profile, i)}
						>
							Delete…
						</Button>
					</li>
				{:else}
					<li class="text-muted-foreground text-sm">No profiles yet.</li>
				{/each}
			</ul>
			<Button bind:ref={newButton} variant="outline" class="justify-self-start" onclick={() => ask()}>New profile</Button>
		</div>
	</Field.Set>
{/if}

{#if naming}
	<Dialog.Root open onOpenChange={(open) => !open && (naming = undefined)}>
		<Dialog.Content class="sm:max-w-md">
			<form onsubmit={submit} class="grid min-w-0 gap-4">
				<Dialog.Header>
					<Dialog.Title class="wrap-anywhere">
						{naming.profile ? `Rename the profile ${naming.profile.name}` : 'New profile'}
					</Dialog.Title>
					<Dialog.Description>
						{naming.profile ? 'Its logins stay as they are.' : 'A new profile is empty. Sign in to your websites in it once.'}
					</Dialog.Description>
				</Dialog.Header>
				<Field.Field data-invalid={!!nameError}>
					<Field.Label for="{uid}-name">Name</Field.Label>
					<Input
						id="{uid}-name"
						bind:value={name}
						required
						spellcheck="false"
						autocomplete="off"
						aria-invalid={!!nameError}
						aria-describedby={nameError ? `${uid}-name-error` : undefined}
						onfocus={(e) => e.currentTarget.select()}
					/>
					{#if nameError}<Field.Error id="{uid}-name-error" class="wrap-anywhere">{nameError}</Field.Error>{/if}
				</Field.Field>
				<Dialog.Footer>
					<Button variant="outline" onclick={() => (naming = undefined)}>Cancel</Button>
					<Button type="submit" disabled={busy}>{naming.profile ? 'Rename' : 'Create'}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
{/if}

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
