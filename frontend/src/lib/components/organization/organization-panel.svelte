<script lang="ts">
	import { Tabs } from 'bits-ui';
	import { OrganizationsService, WikiService } from '#lib/infra/backend.ts';
	import type { Account, Membership, OrganizationDetails } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import Internet from '#lib/components/organization/internet.svelte';
	import DirectoryState from '#lib/components/organization/organization-directory.svelte';
	import Groups from '#lib/components/organization/organization-groups.svelte';
	import Log from '#lib/components/organization/organization-log.svelte';
	import Members from '#lib/components/organization/organization-members.svelte';
	import PolicyRules from '#lib/components/organization/organization-policy.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { lockWarning } from '#lib/domain/lock.ts';
	import { hostOf, labelOf } from '#lib/domain/organizations.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { t, tn, tm, type Key } from '#lib/domain/i18n/index.ts';

	interface Props {
		account: Account;
		org: { id: string; name: string; role?: string };
		/** Whether the server has a relay. */
		relay: boolean;
		/** The user is not in it anymore. */
		onleft: () => void;
	}

	let { account, org, relay, onleft }: Props = $props();

	let details = $state.raw<OrganizationDetails>();
	let error = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	let tab = $state('members');

	const membership = $derived(organizations.memberships.find((m) => m.account === account.id && m.org === org.id));
	const mine = $derived(details?.role);

	const tabs: { value: string; label: Key }[] = [
		{ value: 'members', label: 'Members' },
		{ value: 'groups', label: 'Groups' },
		{ value: 'computer', label: 'This computer' },
		{ value: 'policy', label: 'Policy' },
		{ value: 'more', label: 'More' }
	];

	let latest = 0;
	async function load() {
		const turn = ++latest;
		const next = await OrganizationsService.Organization(account.id, org.id);
		if (turn === latest) details = next;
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

	const reviewed = () =>
		attempt(async () => {
			await OrganizationsService.Reviewed(account.id, org.id);
			await load();
		});

	function askAccept(m: Membership) {
		question = {
			title: t('Accept the new key of {name}?', { name: m.name }),
			description: t('Only accept it if an Owner has told you, outside of FoxTerm, that the organization has a new key and that it is {key}. Otherwise, somebody else may be running the server.', { key: m.newKey }),
			action: t('Accept the new key'),
			run: () => OrganizationsService.AcceptKey(m.account, m.org, m.newKey)
		};
	}

	async function askDelete() {
		// If this computer cannot tell, the user still has to know that the wiki goes too.
		const wiki = await WikiService.Look(account.id, org.id).catch(() => undefined);
		const pages = wiki?.pages?.length;
		const wikiText = wiki?.old ? '' : pages ? ` ${tn(pages, 'Its wiki is deleted too, with {count} page.', 'Its wiki is deleted too, with {count} pages.')}` : wiki?.ready ? '' : ` ${t('Its wiki is deleted too.')}`;
		question = {
			title: t('Delete {name}?', { name: org.name }),
			option: pages ? t('Export the wiki as Markdown files first') : undefined,
			description: `${t('Everybody loses their membership at once. This cannot be undone.')}${wikiText}${lockWarning(organizations.accounts, organizations.memberships, { account: account.id, org: org.id })}`,
			action: t('Delete organization'),
			run: async (first) => {
				if (first && !(await WikiService.Export(account.id, org.id, t('{name} wiki', { name: org.name }), false)).folder)
					throw new Error(t('The wiki was not exported, so nothing was deleted.'));
				await OrganizationsService.DeleteOrganization(account.id, org.id);
				onleft();
			}
		};
	}
</script>

<section class="grid gap-4 rounded-lg border px-4 py-4" aria-label={org.name}>
	<div class="grid gap-1">
		<div class="flex flex-wrap items-center gap-2">
			<h3 class="min-w-0 truncate text-base font-medium">{org.name}</h3>
			<Badge variant="outline">{labelOf(mine ?? org.role)}</Badge>
		</div>
		<p class="text-muted-foreground wrap-anywhere">{t('On {server}', { server: hostOf(account.address) })}</p>
	</div>

	<!-- What the user has to act on stays in view, whatever tab is open. -->
	{#if membership?.newKey}
		<div class="grid gap-2 rounded-lg border border-amber-500/70 px-3 py-2" role="status">
			<p>{t('This organization has a new key. Until you accept it, nobody there can connect to this computer, and it connects to nobody. Compare the key with an Owner first.')}</p>
			<p class="font-mono text-xs wrap-anywhere select-text">{membership.newKey}</p>
			<Button variant="outline" size="sm" class="justify-self-start" onclick={() => askAccept(membership)}>{t('Accept the new key…')}</Button>
		</div>
	{:else if membership?.problem}
		<p class="rounded-lg border border-amber-500/70 px-3 py-2 wrap-anywhere" role="status">{tm(membership.problem)}</p>
	{/if}
	<!-- Others can do nothing about it. -->
	{#if details?.review && mine === 'owner'}
		<div class="grid gap-2 rounded-lg border border-amber-500/70 px-3 py-2">
			<p>
				{t('This server was restored from a backup. Members, roles, and devices that were removed or changed after the backup are as they were before. Look at the whole list, and remove who should not be here.')}
			</p>
			<Button variant="outline" size="sm" class="justify-self-start" disabled={busy} onclick={reviewed}>{t('I have checked the list')}</Button>
		</div>
	{/if}
	{#if error}
		<div class="flex flex-wrap items-center gap-3">
			<p class="text-destructive min-w-0 flex-1 wrap-anywhere" role="alert">{error}</p>
			<Button variant="outline" size="sm" disabled={busy} onclick={() => attempt(load)}>{t('Try again')}</Button>
		</div>
	{/if}

	{#snippet loading()}
		{#if !error}<p class="text-muted-foreground" role="status">{t('Loading…')}</p>{/if}
	{/snippet}

	<Tabs.Root bind:value={tab} class="grid gap-4">
		<Tabs.List class="flex flex-wrap gap-x-4 border-b" aria-label={t('About {name}', { name: org.name })}>
			{#each tabs as item (item.value)}
				<Tabs.Trigger
					value={item.value}
					class="text-muted-foreground hover:text-foreground data-[state=active]:border-primary data-[state=active]:text-foreground focus-visible:ring-ring/50 -mb-px rounded-t-sm border-b-2 border-transparent px-0.5 pb-2 font-medium outline-none focus-visible:ring-[3px]"
				>
					{t(item.label)}{#if item.value === 'members' && details}<span class="text-muted-foreground ml-1 font-normal">· {details.list?.length ?? 0}</span>{/if}
				</Tabs.Trigger>
			{/each}
		</Tabs.List>

		<Tabs.Content value="members" class="outline-none">
			{#if details}<Members account={account.id} {details} onchange={load} {onleft} />{:else}{@render loading()}{/if}
		</Tabs.Content>
		<Tabs.Content value="groups" class="outline-none">
			{#if details}<Groups account={account.id} {details} onchange={load} />{:else}{@render loading()}{/if}
		</Tabs.Content>
		<Tabs.Content value="computer" class="outline-none">
			<Internet account={account.id} org={org.id} offered={relay} />
		</Tabs.Content>
		<Tabs.Content value="policy" class="outline-none">
			{#if details}<PolicyRules account={account.id} {details} onchange={load} />{:else}{@render loading()}{/if}
		</Tabs.Content>
		<Tabs.Content value="more" class="grid gap-5 outline-none">
			{#if details}
				<Log account={account.id} {details} />
				{#if mine === 'owner'}<DirectoryState account={account.id} {details} onchange={load} />{/if}
			{:else}
				{@render loading()}
			{/if}
			{#if membership?.oldKey}
				<section class="grid gap-1" aria-label={t('Key of {name}', { name: org.name })}>
					<h4 class="font-medium">{t('Organization key')}</h4>
					<p class="text-muted-foreground">{t('Compare it once with an Owner, to be sure that nobody is between you and the server.')}</p>
					<p class="font-mono text-xs wrap-anywhere select-text">{membership.oldKey}</p>
				</section>
			{/if}
			{#if mine === 'owner'}
				<section class="border-destructive/50 grid gap-2 rounded-lg border px-3 py-3" aria-label={t('Delete {name}', { name: org.name })}>
					<h4 class="font-medium">{t('Delete organization')}</h4>
					<p class="text-muted-foreground">{t('Everybody loses their membership at once. This cannot be undone.')}</p>
					<Button variant="outline" size="sm" class="text-destructive justify-self-start" onclick={askDelete}>{t('Delete organization…')}</Button>
				</section>
			{/if}
		</Tabs.Content>
	</Tabs.Root>
</section>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
