<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Internet } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { shortName } from '#lib/domain/sharing.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { formatDate, t, tm } from '#lib/domain/i18n/index.ts';

	interface Props {
		account: string;
		org: string;
		/** Whether the server has a relay. */
		offered: boolean;
	}

	let { account, org, offered }: Props = $props();

	const uid = $props.id();
	let info = $state.raw<Internet>();
	let error = $state('');
	let busy = $state(false);

	const approved = $derived(info?.approved ?? []);
	const status = $derived(
		!info?.on && !info?.own
			? ''
			: !settings.current.remoteAccess
				? t('Off for now, because remote access is off. Turn it on in Settings > Remote access.')
				: info.online
					? info.on
						? t('Members can reach this computer from anywhere.')
						: t('Your own computers can reach this one from anywhere.')
					: info.problem
						? t('Not connected to the relay: {problem}', { problem: tm(info.problem) })
						: info.own || organizations.shared.length
							? t('Connecting to the relay…')
							: t('This computer connects to the relay once you share something.')
	);

	$effect(() => {
		// Something has changed.
		void organizations.shared;
		void OrganizationsService.Internet(account, org).then(
			(next) => (info = next),
			(e) => (error = errorText(e))
		);
	});

	async function attempt(action: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		} finally {
			info = await OrganizationsService.Internet(account, org).catch(() => info);
			busy = false;
		}
	}
</script>

{#if info && (offered || info.on || info.own || approved.length)}
	<div class="grid gap-4">
		<p class="text-muted-foreground">{t('How others reach this computer. These choices only apply here, not to other members.')}</p>
		{#if offered || info.on}
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="{uid}-on">{t('Allow over the internet')}</Field.Label>
				<Field.Description>
					{t('Let the people that you share with connect without a VPN, through the relay of the server. It cannot read what it carries. You let in each new computer here, after you have compared a code.')}
				</Field.Description>
			</Field.Content>
			<Switch id="{uid}-on" disabled={busy} bind:checked={() => !!info?.on, (on) => attempt(() => OrganizationsService.SetInternet(account, org, on))} />
		</Field.Field>
		{/if}
		{#if offered}
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="{uid}-direct">{t('Leave the relay if possible')}</Field.Label>
				<Field.Description>
					{t('After a computer was let in, both try to connect directly, which is faster. Then each learns the internet address of the other. This also counts for the computers that others share with you.')}
				</Field.Description>
			</Field.Content>
			<Switch id="{uid}-direct" disabled={busy} bind:checked={() => !!info?.direct, (on) => attempt(() => OrganizationsService.SetDirect(account, org, on))} />
		</Field.Field>
		{/if}
		{#if offered || info.own}
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="{uid}-own">{t('Your own computers too')}</Field.Label>
				<Field.Description>
					{t('Your other computers reach this one without a VPN as well, with everything that they can do in the same network. Add them there first: a new one cannot be added over the internet. Both have to be in this organization.')}
				</Field.Description>
			</Field.Content>
			<Switch id="{uid}-own" disabled={busy} bind:checked={() => !!info?.own, (on) => attempt(() => OrganizationsService.SetOwn(account, org, on))} />
		</Field.Field>
		{/if}
		{#if status}<p class="text-sm wrap-anywhere" role="status">{status}</p>{/if}
		{#if approved.length}
			<ul class="grid gap-2" aria-label={t('Computers that you have let in')}>
				{#each approved as a (`${a.member} ${a.device}`)}
					<li class="flex items-center gap-3 text-sm">
						<div class="min-w-0 flex-1">
							<p class="wrap-anywhere">{a.computer || t('A computer')} <span class="text-muted-foreground">{t('of {name}', { name: shortName(a.name) })}</span></p>
							<p class="text-muted-foreground">{t('let in on {date}', { date: formatDate(a.added) })}</p>
						</div>
						<Button
							variant="outline"
							size="sm"
							disabled={busy}
							aria-label={t('Remove {computer} of {name}', { computer: a.computer, name: shortName(a.name) })}
							onclick={() => attempt(() => OrganizationsService.Disapprove(account, org, a.member, a.device))}>{t('Remove')}</Button
						>
					</li>
				{/each}
			</ul>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	</div>
{:else if info}
	<p class="text-muted-foreground">{t('The server of this organization has no relay. Others reach this computer only in the same network or over a VPN.')}</p>
{:else if error}
	<p class="text-destructive wrap-anywhere" role="alert">{error}</p>
{:else}
	<p class="text-muted-foreground" role="status">{t('Loading…')}</p>
{/if}
