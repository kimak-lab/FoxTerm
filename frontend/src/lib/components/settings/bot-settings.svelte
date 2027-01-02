<script lang="ts">
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { syncText } from '#lib/domain/bots.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	const servers = $derived(bots.servers.map((a) => ({ value: a.id, label: hostOf(a.address) })));
	const sync = $derived(bots.sync);
	const account = $derived(servers.find((s) => s.value === sync?.account) ?? servers[0]);
	const on = $derived(!!sync?.on);
	const problem = $derived(sync ? syncText(sync, bots.server) : '');
	let busy = $state(false);

	async function choose(id: string) {
		busy = true;
		await bots.setSync(id);
		busy = false;
	}
</script>

<Field.Set>
	<Field.Legend>{t('Bots')}</Field.Legend>
	<Field.Group>
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="sync-bots">{t('Use them on all your computers')}</Field.Label>
				<Field.Description>
					{#if account}
						{t('FoxTerm keeps your bots and what was said in their chats on {server}, also what commands return. Nobody in your organizations sees them, but whoever runs the server can read them.', { server: account.label })}
					{:else}
						{t('Sign in to the server of your organization first, under Organizations.')}
					{/if}
				</Field.Description>
			</Field.Content>
			<Switch id="sync-bots" disabled={busy || (!account && !on)} bind:checked={() => on, (now) => void choose(now ? (account?.value ?? '') : '')} />
		</Field.Field>
		{#if on && servers.length > 1}
			<Field.Field>
				<Field.Label for="sync-server">{t('Server')}</Field.Label>
				<Select.Root type="single" items={servers} bind:value={() => account?.value ?? '', (v) => void choose(v)}>
					<Select.Trigger id="sync-server" class="w-full" disabled={busy}><Select.Value /></Select.Trigger>
					<Select.Content>
						{#each servers as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
				<Field.Description>{t('What is on the other server stays there.')}</Field.Description>
			</Field.Field>
		{/if}
		{#if on}
			<p class="text-sm" aria-live="polite">
				{#if problem}<span class="text-amber-700 dark:text-amber-400">{problem}</span>{:else if !sync?.unsent}{t('The server has all of them.')}{/if}
				{#if sync?.unsent}{tn(sync.unsent, '{count} chat is only on this computer.', '{count} chats are only on this computer.')}{/if}
			</p>
		{:else if sync?.asked}
			<p class="text-muted-foreground text-sm">{t('What the server already has stays there, and on your other computers.')}</p>
		{/if}
		{#if bots.syncError}<p class="text-destructive text-sm wrap-anywhere" role="alert">{bots.syncError}</p>{/if}
	</Field.Group>
</Field.Set>
