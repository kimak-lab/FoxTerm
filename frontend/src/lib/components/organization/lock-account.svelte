<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Account, AccountView } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** A server that the user is signed in to without being in an organization there, and what they can do about it. */
	let { account }: { account: Account } = $props();

	const uid = $props.id();
	let view = $state.raw<AccountView>();
	let error = $state('');
	let busy = $state(false);
	let code = $state('');
	let name = $state('');
	let result = $state<'' | 'joined' | 'waiting'>('');

	const host = $derived(hostOf(account.address));
	const claimable = $derived(!!view?.me.claimable && !view.me.operator);
	const joined = $derived(result === 'joined' || !!view?.me.organizations?.some((o) => o.member));

	async function load() {
		view = await OrganizationsService.Look(account.id);
	}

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

	$effect(() => void attempt(load));

	function found(e: SubmitEvent) {
		e.preventDefault();
		void attempt(async () => {
			try {
				const got = await OrganizationsService.Found(account.id, claimable ? code : '', name);
				result = got.waiting ? 'waiting' : 'joined';
			} catch (e) {
				// The code can have worked although the rest has not, and it works only once.
				await load().catch(() => {});
				throw e;
			}
		});
	}
</script>

<section class="grid gap-3 rounded-lg border px-4 py-3 text-sm" aria-label={host}>
	<div class="flex items-start gap-3">
		<div class="min-w-0 flex-1">
			<h2 class="truncate font-medium">{host}</h2>
			<p class="text-muted-foreground wrap-anywhere">{account.person.email || account.person.name}</p>
		</div>
		<Button variant="outline" size="sm" aria-label={t('Sign out of {server}', { server: host })} disabled={busy} onclick={() => attempt(() => OrganizationsService.SignOut(account.id, false))}>{t('Sign out')}</Button>
	</div>
	{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
	{#if joined}
		<p role="status">{t('You are in. FoxTerm opens in a moment.')}</p>
	{:else if result === 'waiting'}
		<p role="status">
			{t('The login provider has not confirmed your email address, so an Owner or Admin has to let you in. Tell them that you are waiting.')}
		</p>
	{:else if view && (claimable || view.me.operator)}
		<form class="grid gap-3" onsubmit={found}>
			{#if claimable}
				<p>{t('Nobody runs this server yet. If you have installed it, make the first organization here. Otherwise, ask whoever has.')}</p>
				<Field.Field>
					<Field.Label for="{uid}-code">{t('Code from the log of the server')}</Field.Label>
					<Input id="{uid}-code" class="font-mono" bind:value={code} required spellcheck="false" autocomplete="off" />
				</Field.Field>
			{:else}
				<p>{t('You run this server, and are in no organization there. Make one, or join one with an invitation.')}</p>
			{/if}
			<Field.Field>
				<Field.Label for="{uid}-name">{t('Name of your organization')}</Field.Label>
				<Input id="{uid}-name" bind:value={name} required maxlength={100} autocomplete="off" />
				<Field.Description>{t('You become its Owner, and can invite others.')}</Field.Description>
			</Field.Field>
			<Button type="submit" class="justify-self-start" disabled={busy}>{t('Create organization')}</Button>
		</form>
	{:else if view}
		<p>
			{account.person.email
				? t('You are in no organization here. Ask an Owner or Admin to invite {email}, then sign out and sign in again.', { email: account.person.email })
				: t('You are in no organization here. Ask an Owner or Admin to invite you, then sign out and sign in again.')}
		</p>
	{:else if error}
		<Button variant="outline" size="sm" class="justify-self-start" disabled={busy} onclick={() => attempt(load)}>{t('Try again')}</Button>
	{:else}
		<p class="text-muted-foreground" role="status">{t('Loading…')}</p>
	{/if}
</section>
