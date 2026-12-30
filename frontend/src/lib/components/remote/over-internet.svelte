<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Internet, Membership } from '#lib/domain/types.ts';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { keyOf } from '#lib/domain/focus.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	let infos = $state.raw<Record<string, Internet>>({});
	let error = $state('');
	let busy = $state(false);

	const members = $derived(organizations.memberships);

	async function load(list: Membership[]) {
		try {
			infos = Object.fromEntries(await Promise.all(list.map(async (m) => [keyOf(m), await OrganizationsService.Internet(m.account, m.org)] as const)));
		} catch (e) {
			error = errorText(e);
		}
	}

	$effect(() => {
		// The list is a new one each time that something has changed, also the connection to a relay.
		void load(members);
	});

	function status(info: Internet) {
		if (!info.own || !settings.current.remoteAccess) return '';
		if (info.noRelay) return t('The server of this organization has no relay, so this only works in the same network or over a VPN.');
		if (info.online) return t('Your own computers can reach this one from anywhere.');
		return info.problem ? t('Not connected to the relay: {problem}', { problem: tm(info.problem) }) : t('Connecting to the relay…');
	}

	async function turn(m: Membership, on: boolean) {
		busy = true;
		error = '';
		try {
			await OrganizationsService.SetOwn(m.account, m.org, on);
		} catch (e) {
			error = errorText(e);
		} finally {
			await load(members);
			busy = false;
		}
	}
</script>

{#each members as m, i (keyOf(m))}
	{const info = $derived(infos[keyOf(m)])}
	{#if info}
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="own-internet-{i}">{members.length > 1 ? t('Over the internet, through {organization}', { organization: m.name }) : t('Over the internet')}</Field.Label>
				{#if i === 0}
					<Field.Description>
						{t('Without a VPN, through the relay of the organization, which cannot read what it carries. Your computers that are signed in with the same account are let in without asking, and you are told about each new one. Whoever has your account can do that too. The local network and VPNs are used first, and work also while this is off.')}
					</Field.Description>
				{/if}
				{#if status(info)}<p class="text-sm wrap-anywhere" role="status">{status(info)}</p>{/if}
			</Field.Content>
			<Switch id="own-internet-{i}" disabled={busy} bind:checked={() => info.own, (on) => void turn(m, on)} />
		</Field.Field>
	{/if}
{/each}
{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{tm(error)}</p>{/if}
