<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Invitation, Organization } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import InvitationLink from '#lib/components/organization/invitation-link.svelte';
	import { errorText } from '#lib/domain/errors.ts';
	import { traffic } from '#lib/domain/sharing.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		account: string;
		/** Nobody runs this server yet, so the user can, with the code from its log. */
		claimable: boolean;
		onclaimed: () => void;
	}

	let { account, claimable, onclaimed }: Props = $props();

	const uid = $props.id();
	let error = $state('');
	let busy = $state(false);
	let code = $state('');
	let name = $state('');
	let owner = $state('');
	let list = $state.raw<Organization[]>([]);
	let made = $state.raw<Invitation>();
	/** The organization that gets another Owner, and the address of that person. */
	let appointing = $state('');
	let other = $state('');
	/** The dialog for a new organization. It stays open to show the link for its Owner. */
	let adding = $state(false);
	/** Whether the dialog that is open has made one. */
	let created = $state(false);
	let loaded = $state(false);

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

	const load = async () => {
		list = (await OrganizationsService.AllOrganizations(account)) ?? [];
		loaded = true;
	};

	$effect(() => {
		if (!claimable) void attempt(load);
	});

	function claim(e: SubmitEvent) {
		e.preventDefault();
		void attempt(async () => {
			await OrganizationsService.Claim(account, code);
			onclaimed();
		});
	}

	function add() {
		name = owner = error = '';
		created = false;
		adding = true;
	}

	function create(e: SubmitEvent) {
		e.preventDefault();
		void attempt(async () => {
			const invitation = await OrganizationsService.CreateOrganization(account, { name: name.trim(), owner: owner.trim() });
			// An earlier link stays until there is a new one.
			made = invitation ?? made;
			created = !!invitation;
			if (!created) adding = false;
			await load();
		});
	}

	const confirmOwners = (o: Organization) =>
		attempt(async () => {
			await OrganizationsService.Confirm(account, o.id);
			await load();
		});

	function appoint(e: SubmitEvent) {
		e.preventDefault();
		made = undefined;
		void attempt(async () => {
			made = (await OrganizationsService.Appoint(account, appointing, other.trim())) ?? undefined;
			appointing = other = '';
		});
	}
</script>

<div class="grid gap-3 border-t pt-3">
	<h4 class="font-medium">{t('Server administration')}</h4>
	{#if error && !adding}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	{#if claimable}
		<form class="grid gap-3" onsubmit={claim}>
			<Field.Field>
				<Field.Label for="{uid}-code">{t('Code from the log of the server')}</Field.Label>
				<Input id="{uid}-code" class="font-mono" bind:value={code} required spellcheck="false" autocomplete="off" />
				<Field.Description>{t('Nobody runs this server yet. If you have installed it, its log has a code that works once.')}</Field.Description>
			</Field.Field>
			<Button type="submit" variant="outline" class="justify-self-start" disabled={busy}>{t('Run this server')}</Button>
		</form>
	{:else}
		<p class="text-muted-foreground text-sm">{t('You make organizations here. You do not see who is in them, unless you are invited.')}</p>
		<ul class="grid gap-2" aria-label={t('Organizations on this server')}>
			{#each list as o (o.id)}
				<li class="flex flex-wrap items-center gap-2 text-sm">
					<div class="min-w-0 flex-1">
						<p class="wrap-anywhere">{o.name}</p>
						<!-- The commands of the server need it. -->
						<p class="text-muted-foreground font-mono text-xs wrap-anywhere">{t('ID:')} <span class="select-text">{o.id}</span></p>
						{#if o.relayed}
							<p class="text-muted-foreground text-xs">
								{o.relayLimit
									? t('Over the internet this month: {used} of {limit}', { used: traffic(o.relayed), limit: traffic(o.relayLimit) })
									: t('Over the internet this month: {used}', { used: traffic(o.relayed) })}
							</p>
						{/if}
					</div>
					{#if o.restored}
						<div class="grid basis-full gap-2 rounded-lg border border-amber-500/70 px-3 py-2">
							<p>
								{t('This server was restored from a backup, so whoever was removed as an Owner after it is one again. Nobody can connect until an Owner has looked at the members, and you have confirmed the Owners.')}
							</p>
							<ul class="list-disc pl-5" aria-label={t('Owners of {name}', { name: o.name })}>
								{#each o.restored.owners ?? [] as w (w.email + w.name)}<li class="wrap-anywhere">{w.name} ({w.email})</li>{/each}
							</ul>
							<p class="text-muted-foreground">
								{o.restored.reviewed ? t('If somebody should not be here, ask another Owner to remove them first.') : t('No Owner has looked at the members yet. Ask one that you trust to do it.')}
							</p>
							<div class="flex gap-2">
								{#if o.restored.reviewed}<Button variant="outline" size="sm" disabled={busy} onclick={() => confirmOwners(o)}>{t('These are the right Owners')}</Button>{/if}
								<Button variant="outline" size="sm" disabled={busy} onclick={() => attempt(load)}>{t('Look again')}</Button>
							</div>
						</div>
					{/if}
					{#if appointing === o.id}
						<form class="flex basis-full gap-2" onsubmit={appoint}>
							<Input type="email" required class="min-w-0 flex-1" bind:value={other} autocomplete="off" placeholder={t('name@example.com')} aria-label={t('Email address of the Owner of {name}', { name: o.name })} />
							<Button type="submit" variant="outline" disabled={busy}>{t('Invite')}</Button>
						</form>
					{:else}
						<Button variant="outline" size="sm" aria-label={t('Invite another Owner to {name}', { name: o.name })} onclick={() => ((appointing = o.id), (other = ''))}>{t('Invite another Owner…')}</Button>
					{/if}
				</li>
			{/each}
		</ul>
		{#if list.length}<p class="text-muted-foreground text-xs">{t('Another Owner can only be invited as long as nobody has joined.')}</p>{/if}
		{#if loaded}
			{#if !list.length}<p class="text-muted-foreground text-sm">{t('This server has no organization yet.')}</p>{/if}
			<Button variant={list.length ? 'outline' : 'default'} size="sm" class="justify-self-start" onclick={add}>{t('New organization…')}</Button>
		{/if}
		<!-- The link is not shown again, so it stays here after the dialog is closed. -->
		{#if made && !adding}<InvitationLink invitation={made} />{/if}
	{/if}
</div>

{#if adding}
	<Dialog.Root open onOpenChange={(open) => !open && (adding = false)}>
		<Dialog.Content class="sm:max-w-md" onInteractOutside={(e) => (busy || created) && e.preventDefault()}>
			{#if created && made}
				<Dialog.Header>
					<Dialog.Title>{t('Organization created')}</Dialog.Title>
					<Dialog.Description>{t('Its Owner joins with this link.')}</Dialog.Description>
				</Dialog.Header>
				<InvitationLink invitation={made} />
				{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
				<Dialog.Footer>
					<Button onclick={() => (adding = false)}>{t('Done')}</Button>
				</Dialog.Footer>
			{:else}
				<form class="grid gap-4" onsubmit={create}>
					<Dialog.Header>
						<Dialog.Title>{t('New organization')}</Dialog.Title>
						<Dialog.Description>{t('You make it on this server. Its Owner gets a link to join, and invites the others.')}</Dialog.Description>
					</Dialog.Header>
					<Field.Field>
						<Field.Label for="{uid}-name">{t('Name')}</Field.Label>
						<Input id="{uid}-name" bind:value={name} required maxlength={100} autocomplete="off" placeholder="Acme" />
					</Field.Field>
					<Field.Field>
						<Field.Label for="{uid}-owner">{t('Email address of its Owner')}</Field.Label>
						<Input id="{uid}-owner" type="email" bind:value={owner} required autocomplete="off" spellcheck="false" placeholder={t('name@example.com')} />
						<Field.Description>{t('It can be your own.')}</Field.Description>
					</Field.Field>
					{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
					<Dialog.Footer>
						<Button variant="outline" onclick={() => (adding = false)}>{t('Cancel')}</Button>
						<Button type="submit" disabled={busy}>{t('Create organization')}</Button>
					</Dialog.Footer>
				</form>
			{/if}
		</Dialog.Content>
	</Dialog.Root>
{/if}
