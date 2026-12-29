<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Invitation, Organization } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import InvitationLink from '#lib/components/organization/invitation-link.svelte';
	import { errorText } from '#lib/domain/errors.ts';
	import { traffic } from '#lib/domain/sharing.ts';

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

	const load = async () => (list = (await OrganizationsService.AllOrganizations(account)) ?? []);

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

	function create(e: SubmitEvent) {
		e.preventDefault();
		made = undefined;
		void attempt(async () => {
			made = (await OrganizationsService.CreateOrganization(account, { name: name.trim(), owner: owner.trim() })) ?? undefined;
			name = owner = '';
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

<div class="grid gap-3 rounded-lg border px-3 py-3">
	<h4 class="text-sm font-medium">Run this server</h4>
	{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	{#if claimable}
		<form class="grid gap-3" onsubmit={claim}>
			<Field.Field>
				<Field.Label for="{uid}-code">Code from the log of the server</Field.Label>
				<Input id="{uid}-code" class="font-mono" bind:value={code} required spellcheck="false" autocomplete="off" />
				<Field.Description>Nobody runs this server yet. If you have installed it, its log has a code that works once.</Field.Description>
			</Field.Field>
			<Button type="submit" variant="outline" class="justify-self-start" disabled={busy}>Run this server</Button>
		</form>
	{:else}
		<p class="text-muted-foreground text-sm">You make organizations here. You do not see who is in them, unless you are invited.</p>
		<ul class="grid gap-2" aria-label="Organizations on this server">
			{#each list as o (o.id)}
				<li class="flex flex-wrap items-center gap-2 text-sm">
					<div class="min-w-0 flex-1">
						<p class="wrap-anywhere">{o.name}</p>
						<!-- The commands of the server need it. -->
						<p class="text-muted-foreground font-mono text-xs wrap-anywhere select-text">{o.id}</p>
						{#if o.relayed}<p class="text-muted-foreground text-xs">Over the internet this month: {traffic(o.relayed)}{o.relayLimit ? ` of ${traffic(o.relayLimit)}` : ''}</p>{/if}
					</div>
					{#if o.restored}
						<div class="grid basis-full gap-2 rounded-lg border border-amber-500/70 px-3 py-2">
							<p>
								This server was restored from a backup, so whoever was removed as an Owner after it is one again. Nobody can connect until an Owner has looked at the
								members, and you have confirmed the Owners.
							</p>
							<ul class="list-disc pl-5" aria-label="Owners of {o.name}">
								{#each o.restored.owners ?? [] as w (w.email + w.name)}<li class="wrap-anywhere">{w.name} ({w.email})</li>{/each}
							</ul>
							<p class="text-muted-foreground">
								{o.restored.reviewed ? 'If somebody should not be here, ask another Owner to remove them first.' : 'No Owner has looked at the members yet. Ask one that you trust to do it.'}
							</p>
							<div class="flex gap-2">
								{#if o.restored.reviewed}<Button variant="outline" size="sm" disabled={busy} onclick={() => confirmOwners(o)}>These are the right Owners</Button>{/if}
								<Button variant="outline" size="sm" disabled={busy} onclick={() => attempt(load)}>Look again</Button>
							</div>
						</div>
					{/if}
					{#if appointing === o.id}
						<form class="flex basis-full gap-2" onsubmit={appoint}>
							<Input type="email" required class="min-w-0 flex-1" bind:value={other} autocomplete="off" placeholder="name@example.com" aria-label="Email address of the Owner of {o.name}" />
							<Button type="submit" variant="outline" disabled={busy}>Invite</Button>
						</form>
					{:else}
						<Button variant="outline" size="sm" aria-label="Invite another Owner to {o.name}" onclick={() => ((appointing = o.id), (other = ''))}>Invite another Owner…</Button>
					{/if}
				</li>
			{/each}
		</ul>
		<p class="text-muted-foreground text-xs">Another Owner can only be invited as long as nobody has joined.</p>
		<form class="grid gap-3 border-t pt-3" onsubmit={create}>
			<Field.Field>
				<Field.Label for="{uid}-name">New organization</Field.Label>
				<Input id="{uid}-name" bind:value={name} required maxlength={100} autocomplete="off" placeholder="Name" />
			</Field.Field>
			<Field.Field>
				<Field.Label for="{uid}-owner">Email address of its Owner</Field.Label>
				<Input id="{uid}-owner" type="email" bind:value={owner} required autocomplete="off" spellcheck="false" placeholder="name@example.com" />
				<Field.Description>It can be your own.</Field.Description>
			</Field.Field>
			<Button type="submit" variant="outline" class="justify-self-start" disabled={busy}>Create organization</Button>
		</form>
		{#if made}<InvitationLink invitation={made} />{/if}
	{/if}
</div>
