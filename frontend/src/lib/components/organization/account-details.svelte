<script lang="ts">
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import ServerIcon from '@lucide/svelte/icons/server';
	import { Browser } from '#lib/infra/desktop.ts';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Account, AccountDevice, AccountView } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import Operator from '#lib/components/organization/operator.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { hostOf, sourceOf, systemLabel } from '#lib/domain/organizations.ts';
	import { formatDate, t } from '#lib/domain/i18n/index.ts';

	/** One server that the user has signed in to, with what concerns the sign-in itself. */
	interface Props {
		account: Account;
		/** Missing while signed out, and until the server has answered. */
		view?: AccountView;
		onsignin: () => void;
		onsignout: () => void;
		onforget: () => void;
		onchange: () => Promise<unknown>;
	}

	let { account, view, onsignin, onsignout, onforget, onchange }: Props = $props();

	let question = $state.raw<Question>();

	const host = $derived(hostOf(account.address));
	const shown = $derived(account.signedOut ? undefined : view);
	// This computer first, then the ones used last.
	const devices = $derived([...(shown?.me.devices ?? [])].sort((a, b) => Number(b.this) - Number(a.this) || Date.parse(b.seen) - Date.parse(a.seen)));
	const source = $derived(shown ? sourceOf(shown.server) : '');
	const lonely = $derived(shown && !shown.me.organizations?.some((o) => o.member));


	function askRevoke(d: AccountDevice) {
		question = {
			title: t('Remove {name}?', { name: d.name }),
			description: t('It is signed out of this server at once. To use it again, sign in there again.'),
			action: t('Remove device'),
			run: async () => {
				await OrganizationsService.RevokeDevice(account.id, d.id);
				await onchange();
			}
		};
	}
</script>

<section class="grid gap-3 rounded-lg border px-3 py-3" aria-label={host}>
	<div class="flex flex-wrap items-center gap-3">
		<ServerIcon class="text-muted-foreground size-4 shrink-0" />
		<div class="min-w-0 flex-1 basis-48">
			<h4 class="truncate font-medium">{host}</h4>
			<p class="text-muted-foreground wrap-anywhere">
				{account.signedOut
					? t('You are signed out.')
					: t('Signed in as {name}', { name: account.person.email ? `${account.person.name} (${account.person.email})` : account.person.name })}
			</p>
		</div>
		{#if account.signedOut}
			<Button size="sm" onclick={onsignin}>{t('Sign in again')}</Button>
			<Button variant="outline" size="sm" aria-label={t('Remove {name}', { name: host })} onclick={onforget}>{t('Remove…')}</Button>
		{:else}
			<Button variant="outline" size="sm" aria-label={t('Sign out of {server}', { server: host })} onclick={onsignout}>{t('Sign out…')}</Button>
		{/if}
	</div>

	{#if shown}
		{#if lonely}<p class="text-muted-foreground">{t('You are not in an organization on this server yet. Ask for an invitation.')}</p>{/if}

		<div class="grid gap-2 border-t pt-3">
			<div>
				<h5 class="font-medium">{t('Your devices')} <span class="text-muted-foreground font-normal">· {devices.length}</span></h5>
				<p class="text-muted-foreground text-xs">{t('Signed in to this server with your account. Remove the ones that you do not use anymore.')}</p>
			</div>
			<ul class="divide-y rounded-lg border" aria-label={t('Your devices')}>
				{#each devices as d (d.id)}
					<li class="flex items-center gap-3 px-3 py-2">
						<span class="bg-muted flex size-8 shrink-0 items-center justify-center rounded-full" aria-hidden="true"><LaptopIcon class="size-4" /></span>
						<div class="min-w-0 flex-1">
							<p class="flex items-center gap-2">
								<span class="truncate font-medium">{d.name}</span>
								{#if d.this}<Badge variant="secondary">{t('This computer')}</Badge>{/if}
							</p>
							<p class="text-muted-foreground text-xs">{systemLabel(d.system)} · {d.this ? '' : `${t('last seen {date}', { date: formatDate(d.seen) })} · `}{t('added {date}', { date: formatDate(d.added) })}</p>
						</div>
						{#if !d.this}<Button variant="outline" size="sm" aria-label={t('Remove {name}', { name: d.name })} onclick={() => askRevoke(d)}>{t('Remove…')}</Button>{/if}
					</li>
				{/each}
			</ul>
		</div>

		{#if shown.me.operator || shown.me.claimable}<Operator account={account.id} claimable={!shown.me.operator} onclaimed={onchange} />{/if}

		<p class="text-muted-foreground text-xs wrap-anywhere">
			{t('FoxTerm Server {release} · signs in with {provider}', { release: shown.server.release, provider: shown.server.provider })}
			{#if source}· <button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(source)}>{t('source code')}</button>{/if}
		</p>
	{/if}
</section>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
