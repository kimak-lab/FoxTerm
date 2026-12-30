<script lang="ts">
	import { LockReason, Status, UpdateService } from '#lib/infra/backend.ts';
	import { Application, Browser } from '#lib/infra/desktop.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import Join from '#lib/components/organization/join.svelte';
	import LockAccount from '#lib/components/organization/lock-account.svelte';
	import SignIn from '#lib/components/organization/sign-in.svelte';
	import UpdateDialog from '#lib/components/shell/update-dialog.svelte';
	import type { Update } from '#lib/domain/types.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { silentText } from '#lib/domain/lock.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { lock } from '#lib/state/lock.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { updates } from '#lib/state/update.svelte.ts';
	import { t, tm, tn } from '#lib/domain/i18n/index.ts';

	/** All that the window shows while FoxTerm is locked. No name of a project may be here: somebody was maybe removed. */

	const GUIDE = 'https://github.com/kimak-lab/FoxTerm/blob/main/server/docs/install.md';

	$effect(() => settings.connect());
	$effect(() => organizations.connect());
	$effect(() => updates.connect());
	$effect(() => projects.connect());

	let joining = $state(false);
	/** The server to sign in to, or empty for one that the user enters. */
	let signingIn = $state<string>();
	let updating = $state.raw<Update>();
	let version = $state('');
	let updatable = $state(false);
	let checking = $state(false);
	/** "latest", or why the check did not work. */
	let checked = $state('');
	const checkedText = $derived(checked === 'latest' ? t('You have the latest version.') : checked && t('Cannot check for updates: {error}', { error: checked }));

	void UpdateService.Info().then((i) => ((version = i.version), (updatable = i.updatable)));

	const reason = $derived(lock.now.reason);
	const signedIn = $derived(organizations.accounts.filter((a) => !a.signedOut));
	const signedOut = $derived(organizations.accounts.filter((a) => a.signedOut));
	const running = $derived(
		projects.local.flatMap((p) => p.terminals ?? []).filter((one) => one.status !== Status.Saved && one.status !== Status.Ended).length
	);

	async function check() {
		checking = true;
		checked = '';
		try {
			if (!(await UpdateService.Check())) checked = 'latest';
		} catch (e) {
			checked = errorText(e);
		} finally {
			checking = false;
		}
	}
</script>

<main class="h-svh overflow-y-auto">
	<div class="mx-auto grid min-h-full max-w-lg content-center gap-6 px-6 py-10">
		{#if reason === LockReason.Refused}
			<h1 class="text-xl font-semibold">{t('FoxTerm is locked')}</h1>
			<p class="text-sm wrap-anywhere select-text" role="alert">{tm(lock.now.problem)}</p>
		{:else if reason === LockReason.Offline}
			<div class="grid gap-2">
				<h1 class="text-xl font-semibold">{silentText(organizations.accounts)}</h1>
				<p class="text-sm" role="status">
					{t('FoxTerm works for 7 days without your server, and they are over. It tries again all the time, and opens as soon as the server answers.')}
				</p>
			</div>
		{:else}
			<div class="grid gap-2">
				<h1 class="text-xl font-semibold">{t('FoxTerm needs an organization')}</h1>
				<p class="text-muted-foreground text-sm">
					{t('An organization is on a server that you or your company runs. It says who is a member, and never sees your terminals. You can also run one for yourself, on this computer.')}
				</p>
			</div>
		{/if}

		{#if running}
			<p class="rounded-lg border px-4 py-3 text-sm" role="status">
				{tn(running, '{count} program keeps running. You see it again once FoxTerm is open.', '{count} programs keep running. You see them again once FoxTerm is open.')}
			</p>
		{/if}

		{#if reason !== LockReason.Refused}
			{#if organizations.error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{organizations.error}</p>{/if}
			{#each signedOut as a (a.id)}
				<div class="flex items-center gap-3 rounded-lg border px-4 py-3 text-sm">
					<p class="min-w-0 flex-1 wrap-anywhere">{t('{server} does not know this computer anymore.', { server: hostOf(a.address) })}</p>
					<Button size="sm" onclick={() => (signingIn = a.address)}>{t('Sign in again')}</Button>
				</div>
			{/each}
			{#if reason !== LockReason.Offline}
				{#each signedIn as a (a.id)}<LockAccount account={a} />{/each}
			{/if}
			<div class="flex flex-wrap gap-2">
				<Button variant={organizations.accounts.length ? 'outline' : 'default'} onclick={() => (signingIn = '')}>{t('Sign in to a server')}</Button>
				<Button variant="outline" onclick={() => (joining = true)}>{t('Join with an invitation')}</Button>
			</div>
			<p class="text-sm">
				{t('No server yet?')}
				<button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(GUIDE)}>{t('Install one on this computer or on another one')}</button>
			</p>
		{/if}

		<footer class="text-muted-foreground grid gap-2 border-t pt-4 text-sm">
			<div class="flex flex-wrap items-center gap-2">
				<p class="min-w-0 flex-1">{t('Version {version}', { version })}</p>
				{#if updates.available}
					<Button size="sm" onclick={() => (updating = updates.available ?? undefined)}>{t('Update to v{version}', { version: updates.available.version })}</Button>
				{:else if updatable}
					<Button variant="outline" size="sm" disabled={checking} onclick={check}>{checking ? t('Checking…') : t('Check for updates')}</Button>
				{/if}
				<Button variant="outline" size="sm" onclick={() => Application.Quit()}>{running ? t('Stop all terminals and quit') : t('Quit')}</Button>
			</div>
			{#if checkedText}<p class="wrap-anywhere" role="status">{checkedText}</p>{/if}
		</footer>
	</div>
</main>

{#if joining}<Join onclose={() => (joining = false)} onjoined={() => void lock.load()} />{/if}
{#if signingIn !== undefined}<SignIn address={signingIn || undefined} onclose={() => (signingIn = undefined)} />{/if}
{#if updating}<UpdateDialog update={updating} onclose={() => (updating = undefined)} />{/if}
