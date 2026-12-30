<script lang="ts">
	import { tick } from 'svelte';
	import { BrowserService, SettingsService, Install, BrowserKind as Kind } from '#lib/infra/backend.ts';
	import { groups, keyOf, title } from '#lib/domain/own-profiles.ts';
	import type { AgentAccess, AgentTools, OwnProfile, Profile } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import { browserUses, stopTitle, watchedWarning, type TerminalUse } from '#lib/state/browser-uses.svelte.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import BrowserAgents from '#lib/components/browser/browser-agents.svelte';
	import BrowserSites from '#lib/components/browser/browser-sites.svelte';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	const uid = $props.id();

	/** The browser that the user has chosen. Empty means that the app chooses. */
	const chosen = $derived(settings.current.programs.browser);
	const selected = $derived(chosen || settings.detected.browser);
	const choices = $derived(
		!chosen || settings.browsers.some((b) => b.path === chosen)
			? settings.browsers
			: [...settings.browsers, { name: t('Other program'), path: chosen, install: Install.Regular, supported: true }]
	);

	/** Agents do not get Edge yet, which only Windows has here. */
	const edge = $derived(/[\\/]msedge\.exe$/i.test(selected));

	/** Why the choice could not be made. */
	let error = $state('');
	/** Why the chosen browser cannot be used. */
	let problem = $state('');
	/** Not set until they have been read. */
	let profiles = $state.raw<Profile[]>();
	/** Why the profiles cannot be shown. */
	let profilesError = $state('');
	/** The profiles that the user has in Chrome or Brave itself. */
	let own = $state.raw<OwnProfile[]>([]);
	let warning = $state('');
	/** The ID of the profile whose browser is starting. */
	let opening = $state('');

	/** The profile that gets a name, without one for a new profile. */
	let naming = $state.raw<{ profile?: Profile }>();
	let name = $state('');
	/** Who the new profile is for. */
	let kind = $state(Kind.Personal);
	let nameError = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	/** Which agents may use which profile. */
	let access = $state.raw<AgentAccess>();
	/** The profile that the user allows agents to use, or takes that back for. */
	let allowing = $state.raw<Profile>();
	/** What agents use a browser with. Not set until it has been read. */
	let tools = $state.raw<AgentTools>();
	let downloading = $state(false);
	let toolsError = $state('');
	/** There is a profile that agents can be allowed to use. */
	const forAgents = $derived(Object.keys(access?.profiles ?? {}).length > 0);

	let list = $state<HTMLUListElement>();
	let newButton = $state<HTMLElement | null>(null);

	async function load() {
		try {
			profiles = (await BrowserService.Profiles()) ?? [];
			profilesError = '';
			await loadAccess();
			// Only for someone who has a profile for agents: it runs Node.js to ask for its version.
			if (forAgents) await loadTools();
		} catch (e) {
			profiles = undefined;
			profilesError = errorText(e);
		}
	}

	async function loadOwn() {
		try {
			own = (await BrowserService.OwnProfiles()) ?? [];
		} catch (e) {
			error = errorText(e);
		}
	}

	async function openOwn(profile: OwnProfile) {
		error = warning = '';
		opening = keyOf(profile);
		try {
			await BrowserService.OpenOwn(profile.path, profile.directory, '');
		} catch (e) {
			error = errorText(e);
			// It may be gone since the list was read.
			await loadOwn();
		} finally {
			opening = '';
		}
	}

	async function loadAccess() {
		try {
			access = await BrowserService.AgentAccess();
		} catch (e) {
			access = undefined;
			error = errorText(e);
		}
	}

	async function loadTools() {
		try {
			tools = await BrowserService.AgentTools();
		} catch (e) {
			tools = undefined;
			toolsError = errorText(e);
		}
	}

	/** Only the user starts this: nothing else downloads anything. */
	async function download() {
		if (downloading) return;
		downloading = true;
		toolsError = '';
		try {
			await BrowserService.InstallAgentTools();
		} catch (e) {
			toolsError = errorText(e);
		} finally {
			downloading = false;
			await loadTools();
		}
	}

	/** Changes when a project is added or removed, or gets another name or folder. */
	const places = $derived(projects.local.map((p) => `${p.id}\n${p.name}\n${p.path}`).join('\n'));

	$effect(() => {
		void places;
		void loadAccess();
	});

	/** Opens the dialog with the projects as they are now. */
	async function allow(profile: Profile) {
		error = warning = '';
		await loadAccess();
		if (access?.profiles?.[profile.id]) allowing = profile;
	}

	/** The terminal of a use as project/terminal. */
	const who = (use: TerminalUse) => (use.info ? `${use.info.project}/${use.info.name}` : t('a session that is ending'));

	async function stop(use: TerminalUse, button: HTMLElement) {
		const open = button.closest('li')?.querySelector<HTMLElement>('[data-open]');
		await browserUses.stop(use);
		// The button goes away with the use.
		open?.focus();
	}

	function summary(id: string) {
		const of = access?.profiles?.[id];
		if (!of) return '';
		if (of.all) return t('Agents in all projects may use it');
		const names = (of.projects ?? []).filter((p) => p.allowed).map((p) => p.name);
		return names.length ? t('Agents in {names} may use it', { names: names.join(', ') }) : t('No agent may use it');
	}

	$effect(() => {
		void load();
		void loadOwn();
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
		t('Not supported: the sandbox of {sandbox} cannot reach the profiles that FoxTerm keeps.', { sandbox: install === Install.Snap ? 'Snap' : 'Flatpak' });

	async function open(profile: Profile) {
		error = warning = '';
		opening = profile.id;
		try {
			await BrowserService.OpenProfile(profile.id);
		} catch (e) {
			error = errorText(e);
		} finally {
			opening = '';
		}
	}

	function ask(profile?: Profile) {
		name = profile?.name ?? '';
		kind = Kind.Personal;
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
			else if (kind === Kind.ForAgents) await BrowserService.CreateForAgents(name);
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
			title: t('Delete the profile {name}?', { name: profile.name }),
			description: t(
				'All its logins are deleted from this computer, with its cookies, saved passwords, history, bookmarks, and everything else that the browser keeps in it. You have to sign in again on every website. This cannot be undone.'
			),
			action: t('Delete profile'),
			run: async () => {
				try {
					warning = tm(await BrowserService.Delete(profile.id));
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

{#if error || profilesError || warning || access?.warning}
	<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm wrap-anywhere" role="alert">
		{error || profilesError || warning || tm(access?.warning ?? '')}
	</p>
{/if}

<Field.Set class="min-w-0">
	<Field.Legend>{t('Browser')}</Field.Legend>
	<Field.Description>{t('The browser that the profiles of FoxTerm are for.')}</Field.Description>
	<Field.Group class="gap-3">
		{#if !selected}
			<p class="text-sm" role="status">
				{t('No supported browser was found. Install Google Chrome or Brave yourself, or choose another program with Other…. FoxTerm downloads nothing. Without one, you can still use your default browser, but not with the profiles below.')}
			</p>
		{/if}
		{#if choices.length}
			<RadioGroup.Root aria-label={t('Browser')} class="gap-3" bind:value={() => selected, choose}>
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
		<Button variant="outline" class="justify-self-start self-start" aria-label={t('Other browser program…')} onclick={pick}>
			{t('Other…')}
		</Button>
	</Field.Group>
</Field.Set>

{#if profiles}
	<Field.Set class="min-w-0">
		<Field.Legend>{t('Profiles of FoxTerm')}</Field.Legend>
		<Field.Description>{t('Each profile keeps its own logins, cookies, and history, so you sign in once in each.')}</Field.Description>
		<div class="grid gap-3">
			<ul bind:this={list} class="grid gap-3" aria-label={t('Profiles')}>
				{#each profiles as profile, i (profile.id)}
					{const use = $derived(browserUses.ofProfile(profile.id))}
					{const watched = $derived(browserUses.controls(profile.id))}
					<li class="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2">
						<div class="min-w-0 flex-1 basis-40 text-sm">
							<p class="font-medium wrap-anywhere">{profile.name}</p>
							{#if watched}
								<p id="{uid}-watched-{profile.id}" class="text-destructive wrap-anywhere" role="status">{watchedWarning()}</p>
							{/if}
							{#if access?.profiles?.[profile.id]}
								<p class="text-muted-foreground wrap-anywhere">{summary(profile.id)}</p>
								<p class="text-muted-foreground">{t('Sign in with Open, then close the browser window, before agents use it.')}</p>
								<p class="text-muted-foreground">
									{t('A session that is already running gets the browser after you end it and open it again.')}
								</p>
							{:else}
								<p class="text-muted-foreground">{t('Only you. To let agents use a browser, create a new profile for them.')}</p>
							{/if}
						</div>
						<!-- Not disabled meanwhile, which would take the focus away. -->
						<Button
							variant="outline"
							size="sm"
							data-open
							aria-label={t('Open the profile {name}', { name: profile.name })}
							aria-describedby={watched ? `${uid}-watched-${profile.id}` : undefined}
							onclick={() => !opening && open(profile)}
						>
							{t('Open')}
						</Button>
						{#if access?.profiles?.[profile.id]}
							<Button variant="outline" size="sm" aria-label={t('Agents that may use the profile {name}', { name: profile.name })} onclick={() => allow(profile)}>
								{t('Agents…')}
							</Button>
						{/if}
						<Button variant="outline" size="sm" aria-label={t('Rename the profile {name}', { name: profile.name })} onclick={() => ask(profile)}>{t('Rename…')}</Button>
						<Button
							variant="outline"
							size="sm"
							data-delete
							aria-label={t('Delete the profile {name}', { name: profile.name })}
							onclick={() => askDelete(profile, i)}
						>
							{t('Delete…')}
						</Button>
						{#if use}
							<div class="flex basis-full items-center gap-2 text-sm" role="status">
								<p class="min-w-0 flex-1 wrap-anywhere">{t('In use by {name}', { name: who(use) })}</p>
								<Button variant="outline" size="sm" aria-label={t('Stop the browser of {name}', { name: who(use) })} title={stopTitle()} onclick={(e: MouseEvent) => stop(use, e.currentTarget as HTMLElement)}>
									{t('Stop')}
								</Button>
							</div>
						{/if}
					</li>
				{:else}
					<li class="text-muted-foreground text-sm">{t('No profiles yet.')}</li>
				{/each}
			</ul>
			<Button bind:ref={newButton} variant="outline" class="justify-self-start" onclick={() => ask()}>{t('New profile')}</Button>
		</div>
	</Field.Set>
{/if}

{#each groups(own) as group (group.browser)}
	<Field.Set class="min-w-0">
		<Field.Legend>{t('Your profiles in {browser}', { browser: group.browser })}</Field.Legend>
		<Field.Description>
			{t('Found in {browser} on this computer. Open page can use them, with the logins that you have there. Agents cannot, and FoxTerm changes nothing in them.', { browser: group.browser })}
		</Field.Description>
		<ul class="grid gap-3" aria-label={t('Your profiles in {browser}', { browser: group.browser })}>
			{#each group.profiles as profile (profile.directory)}
				<li class="flex flex-wrap items-center gap-3 rounded-lg border px-3 py-2">
					<div class="min-w-0 flex-1 basis-40 text-sm">
						<p class="font-medium wrap-anywhere">{profile.name}</p>
						<p class="text-muted-foreground wrap-anywhere">{profile.account || profile.directory}</p>
					</div>
					<Button variant="outline" size="sm" aria-label={t('Open your profile {name}', { name: title(profile) })} onclick={() => !opening && openOwn(profile)}>
						{t('Open')}
					</Button>
				</li>
			{/each}
		</ul>
	</Field.Set>
{/each}

{#if profiles}<BrowserSites />{/if}

{#if tools && forAgents}
	<Field.Set class="min-w-0">
		<Field.Legend>{t('Browser tools for agents')}</Field.Legend>
		<Field.Description>
			{t(
				'Agents use the browser through chrome-devtools-mcp {version}, a program of Google that Node.js runs. FoxTerm does not include it. Download it once: npm gets it into a folder of FoxTerm, checks that it is the expected file, and runs none of its scripts.',
				{ version: tools.version }
			)}
		</Field.Description>
		<Field.Description>
			{t('Google supports chrome-devtools-mcp with Google Chrome and Chrome for Testing only. Another browser, such as Brave, may work.')}
		</Field.Description>
		<div class="grid justify-items-start gap-3">
			{#if edge}
				<Field.Error>{t('Agents cannot use Microsoft Edge yet. To let them use a browser, choose another one above.')}</Field.Error>
			{/if}
			{#if tools.nodeProblem}<Field.Error class="wrap-anywhere">{tm(tools.nodeProblem)}</Field.Error>{/if}
			{#if toolsError}<Field.Error class="wrap-anywhere">{toolsError}</Field.Error>{/if}
			<p class="text-sm" role="status">
				{#if tools.installed}
					{tools.node ? t('Downloaded. Node.js {version} runs it.', { version: tools.node }) : t('Downloaded.')}
				{:else if downloading}
					{t('Downloading…')}
				{:else}
					{t('Not downloaded yet. Sessions open without the browser until it is.')}
				{/if}
			</p>
			{#if !tools.installed}
				<!-- Not disabled while downloading, which would take the focus away. -->
				<Button variant="outline" disabled={!tools.node} onclick={download}>{t('Download with npm')}</Button>
			{/if}
		</div>
	</Field.Set>
{/if}

{#if naming}
	<Dialog.Root open onOpenChange={(open) => !open && (naming = undefined)}>
		<Dialog.Content class="sm:max-w-md">
			<form onsubmit={submit} class="grid min-w-0 gap-4">
				<Dialog.Header>
					<Dialog.Title class="wrap-anywhere">
						{naming.profile ? t('Rename the profile {name}', { name: naming.profile.name }) : t('New profile')}
					</Dialog.Title>
					<Dialog.Description>
						{naming.profile ? t('Its logins stay as they are.') : t('A new profile is empty. Sign in to your websites in it once.')}
					</Dialog.Description>
				</Dialog.Header>
				<Field.Field data-invalid={!!nameError}>
					<Field.Label for="{uid}-name">{t('Name')}</Field.Label>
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
				{#if !naming.profile}
					<Field.Set class="gap-3">
						<Field.Legend variant="label" id="{uid}-who">{t('Who it is for')}</Field.Legend>
						<RadioGroup.Root bind:value={() => kind as string, (value) => (kind = value as Kind)} aria-labelledby="{uid}-who" class="gap-3">
							<Field.Field orientation="horizontal">
								<RadioGroup.Item id="{uid}-personal" value={Kind.Personal} />
								<Field.Content>
									<Field.Label for="{uid}-personal" class="font-normal">{t('Only you')}</Field.Label>
									<Field.Description>{t('Agents can never use it.')}</Field.Description>
								</Field.Content>
							</Field.Field>
							<Field.Field orientation="horizontal">
								<RadioGroup.Item id="{uid}-agents" value={Kind.ForAgents} />
								<Field.Content>
									<Field.Label for="{uid}-agents" class="font-normal">{t('You and agents')}</Field.Label>
									<Field.Description>{t('No agent can use it until you allow it with the Agents… button.')}</Field.Description>
								</Field.Content>
							</Field.Field>
						</RadioGroup.Root>
					</Field.Set>
				{/if}
				<Dialog.Footer>
					<Button variant="outline" onclick={() => (naming = undefined)}>{t('Cancel')}</Button>
					<Button type="submit" disabled={busy}>{naming.profile ? t('Rename') : t('Create')}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
{/if}

{#if allowing && access?.profiles?.[allowing.id]}
	{const id = $derived(allowing.id)}
	<BrowserAgents
		profile={allowing}
		missing={tools?.installed === false}
		access={access.profiles[id]!}
		refresh={async () => {
			await loadAccess();
			return access?.profiles?.[id];
		}}
		onclose={() => {
			allowing = undefined;
			void loadAccess();
		}}
	/>
{/if}

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
