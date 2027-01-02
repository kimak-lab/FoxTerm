<script lang="ts">
	import CloudIcon from '@lucide/svelte/icons/cloud';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Item from '#lib/components/ui/item/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** Asked once on each computer, before the first chat goes to a server. */
	const servers = $derived(bots.servers.map((a) => ({ value: a.id, label: hostOf(a.address) })));
	let chosen = $state('');
	const account = $derived(servers.find((s) => s.value === chosen) ?? servers[0]);
	let busy = $state(false);

	async function decide(id: string) {
		busy = true;
		await bots.setSync(id);
		busy = false;
	}
</script>

{#if account}
	<Item.Root variant="outline" size="sm" class="m-3 w-auto shrink-0" role="group" aria-label={t('Your bots on all your computers')}>
		<Item.Media variant="icon" class="self-start"><CloudIcon /></Item.Media>
		<Item.Content class="min-w-60">
			<p class="font-medium">{t('Use your bots on all your computers?')}</p>
			<p class="text-muted-foreground wrap-anywhere">
				{t('FoxTerm then keeps them on {server}: their roles, your messages, their answers, the changes to files, and what commands return, which can have code and passwords in it. Nobody in your organizations sees them, but whoever runs the server can read them.', { server: account.label })}
			</p>
			{#if bots.syncError}<p class="text-destructive wrap-anywhere" role="alert">{bots.syncError}</p>{/if}
		</Item.Content>
		<Item.Actions class="flex-wrap">
			{#if servers.length > 1}
				<Select.Root type="single" items={servers} bind:value={() => account.value, (v) => (chosen = v)}>
					<Select.Trigger size="sm" class="max-w-60 min-w-0" aria-label={t('Server')}><Select.Value /></Select.Trigger>
					<Select.Content>
						{#each servers as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
			{/if}
			<Button variant="outline" size="sm" disabled={busy} onclick={() => decide('')}>{t('Only on this computer')}</Button>
			<Button size="sm" disabled={busy} onclick={() => decide(account.value)}>{t('Keep them on the server')}</Button>
		</Item.Actions>
	</Item.Root>
{/if}
