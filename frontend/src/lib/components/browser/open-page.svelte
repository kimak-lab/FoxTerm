<script lang="ts">
	import { BrowserService, SettingsService, BrowserKind as Kind } from '#lib/infra/backend.ts';
	import { browserUses, watchedWarning } from '#lib/state/browser-uses.svelte.ts';
	import type { Browser, Profile, Project } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	const uid = $props.id();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const computer = projects.computerOf(project.id);
	/** What was opened last from the project is kept in this window only, and nowhere else. */
	// svelte-ignore state_referenced_locally
	const key = `foxterm.open-page.${project.id}`;

	function remembered(): { address?: string; profile?: string } {
		try {
			return JSON.parse(localStorage.getItem(key) ?? '{}') ?? {};
		} catch {
			return {};
		}
	}

	const last = remembered();
	let address = $state(last.address ?? '');
	let profileId = $state(last.profile ?? '');
	/** The name of the profile to make, if there is none yet. */
	let name = $state('Work');

	/** Not set until they have been read, or if they cannot be. */
	let profiles = $state.raw<Profile[]>();
	let profilesError = $state('');
	/** The browser that would be started. */
	let browser = $state.raw<Browser>();
	/** Why there is none. */
	let browserError = $state('');
	let error = $state('');
	let busy = $state(false);

	const profile = $derived(profiles?.find((p) => p.id === profileId));
	/** Agents would see what is opened with the chosen profile. */
	const watched = $derived(!!profile && browserUses.controls(profile.id));
	const items = $derived(profiles?.map((p) => ({ value: p.id, label: p.name })) ?? []);
	/** Whether the user has chosen a browser in the settings. */
	const chosen = $derived(settings.current.programs.browser);

	async function loadProfiles() {
		try {
			const list = (await BrowserService.Profiles()) ?? [];
			if (!list.some((p) => p.id === profileId)) profileId = list[0]?.id ?? '';
			profiles = list;
		} catch (e) {
			profilesError = errorText(e);
		}
	}

	async function loadBrowser() {
		try {
			browser = await BrowserService.Selected();
			browserError = '';
		} catch (e) {
			browser = undefined;
			browserError = errorText(e);
		}
	}

	void loadProfiles();
	void loadBrowser();

	async function pick() {
		error = '';
		try {
			const path = await SettingsService.PickProgram(chosen);
			if (!path) return;
			await settings.save((s) => ({ programs: { ...s.programs, browser: path } }));
			await loadBrowser();
		} catch (e) {
			error = errorText(e);
		}
	}

	async function attempt(open: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await open();
			localStorage.setItem(key, JSON.stringify({ address: address.trim(), profile: profileId }));
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!browser || !profiles || busy) return;
		void attempt(async () => {
			if (!profiles!.length) {
				const made = await BrowserService.Create(name);
				profiles = [made];
				profileId = made.id;
			}
			await BrowserService.Open(profileId, address);
		});
	}

	const openInDefault = () => attempt(() => BrowserService.OpenInDefault(address));
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="max-h-[calc(100svh-2rem)] overflow-y-auto sm:max-w-md">
		<form onsubmit={submit} class="grid min-w-0 gap-4">
			<Dialog.Header>
				<Dialog.Title>Open page</Dialog.Title>
				<Dialog.Description class="wrap-anywhere">
					Opens a page of {project.name}{projects.on(project.id)} in a browser window that keeps its own logins.
				</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="{uid}-address">Address</Field.Label>
					<Input
						id="{uid}-address"
						bind:value={address}
						inputmode="url"
						spellcheck="false"
						autocomplete="off"
						autocapitalize="off"
						placeholder="http://localhost:5173"
						aria-describedby={computer ? `${uid}-remote` : undefined}
						onfocus={(e) => e.currentTarget.select()}
					/>
					{#if computer}
						<Field.Description id="{uid}-remote" class="wrap-anywhere">
							The browser runs on this computer, so localhost is this computer and not {computer.name}. Turn on a port under
							Ports to reach a server there.
						</Field.Description>
					{/if}
				</Field.Field>
				{#if browser}
					{#if profiles?.length}
						<Field.Field>
							<Field.Label for="{uid}-profile">Profile</Field.Label>
							<Select.Root type="single" {items} bind:value={profileId}>
								<Select.Trigger id="{uid}-profile" class="w-full min-w-0" aria-describedby={watched ? `${uid}-watched` : undefined}>
									<Select.Value />
								</Select.Trigger>
								<Select.Content>
									{#each items as item (item.value)}
										<Select.Item {...item} />
									{/each}
								</Select.Content>
							</Select.Root>
							{#if watched}
								<p id="{uid}-watched" class="text-destructive text-sm" role="alert">{watchedWarning}</p>
							{:else if profile?.kind === Kind.ForAgents}
								<Field.Description>
									Sign in to your websites here before agents use this profile, then close the browser window.
								</Field.Description>
							{/if}
						</Field.Field>
					{:else if profiles}
						<Field.Field>
							<Field.Label for="{uid}-name">Name of your first profile</Field.Label>
							<Input id="{uid}-name" bind:value={name} spellcheck="false" autocomplete="off" />
							<Field.Description>A profile keeps its own logins, so you sign in once in it.</Field.Description>
						</Field.Field>
					{/if}
					<p class="text-muted-foreground text-sm wrap-anywhere">Browser: {browser.name}</p>
					{#if profilesError}<Field.Error class="wrap-anywhere">{profilesError}</Field.Error>{/if}
				{:else if browserError}
					<div class="grid gap-2 text-sm" role="status">
						<p class="wrap-anywhere">{chosen ? browserError : 'No supported browser was found.'}</p>
						<p class="text-muted-foreground">
							Install Google Chrome or Brave yourself, choose another program with Other…, or open the page in your default
							browser, without a profile of FoxTerm. FoxTerm downloads nothing.
						</p>
						<Button variant="outline" class="justify-self-start" aria-label="Other browser program…" onclick={pick}>Other…</Button>
					</div>
				{/if}
				{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>Cancel</Button>
				<Button variant="outline" disabled={busy} onclick={openInDefault}>Open in default browser</Button>
				<Button type="submit" disabled={busy || !browser || !profiles} aria-describedby={watched ? `${uid}-watched` : undefined}>
					Open
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
