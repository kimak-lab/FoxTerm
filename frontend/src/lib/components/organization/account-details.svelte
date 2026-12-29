<script lang="ts">
	import { Browser } from '#lib/infra/desktop.ts';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Account, AccountDevice, AccountView, Membership } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import Internet from '#lib/components/organization/internet.svelte';
	import Operator from '#lib/components/organization/operator.svelte';
	import OrganizationMembers from '#lib/components/organization/organization-members.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { labelOf, sourceOf } from '#lib/domain/organizations.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';

	let { account }: { account: Account } = $props();

	let view = $state.raw<AccountView>();
	let error = $state('');
	let question = $state.raw<Question>();

	const mine = $derived(view?.me.organizations?.filter((o) => o.member) ?? []);
	const known = (org: string) => organizations.memberships.find((m) => m.account === account.id && m.org === org);
	const devices = $derived(view?.me.devices ?? []);
	const source = $derived(view ? sourceOf(view.server) : '');

	const date = (at: string) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' });

	let latest = 0;
	export async function load() {
		const turn = ++latest;
		error = '';
		try {
			const next = await OrganizationsService.Look(account.id);
			if (turn === latest) view = next;
		} catch (e) {
			if (turn === latest) error = errorText(e);
		}
	}

	$effect(() => void load());

	function askAccept(m: Membership) {
		question = {
			title: `Accept the new key of ${m.name}?`,
			description: `Only accept it if an Owner has told you, outside of FoxTerm, that the organization has a new key and that it is ${m.newKey}. Otherwise, somebody else may be running the server.`,
			action: 'Accept the new key',
			run: () => OrganizationsService.AcceptKey(m.account, m.org, m.newKey)
		};
	}

	function askRevoke(d: AccountDevice) {
		question = {
			title: `Remove ${d.name}?`,
			description: 'It is signed out of this server at once. To use it again, sign in there again.',
			action: 'Remove device',
			run: async () => {
				await OrganizationsService.RevokeDevice(account.id, d.id);
				await load();
			}
		};
	}
</script>

{#if error}
	<div class="flex flex-wrap items-center gap-3">
		<p class="text-destructive min-w-0 flex-1 text-sm wrap-anywhere" role="alert">{error}</p>
		<Button variant="outline" size="sm" onclick={load}>Try again</Button>
	</div>
{/if}
{#if view}
	<div class="grid gap-3">
		{#each mine as o (o.id)}
			<Collapsible.Root class="grid gap-3 rounded-lg border px-3 py-2">
				<div class="flex items-center gap-3">
					<p class="min-w-0 flex-1 truncate text-sm font-medium">{o.name}</p>
					<Badge variant="outline">{labelOf(o.role)}</Badge>
					<Collapsible.Trigger>
						{#snippet child({ props })}<Button {...props} variant="outline" size="sm" aria-label="Members of {o.name}">Members</Button>{/snippet}
					</Collapsible.Trigger>
				</div>
				{const membership = $derived(known(o.id))}
				{#if membership?.newKey}
					<div class="grid gap-2 rounded-lg border border-amber-500/70 px-3 py-2 text-sm" role="status">
						<p>This organization has a new key. Until you accept it, nobody there can connect to this computer, and it connects to nobody. Compare the key with an Owner first.</p>
						<p class="font-mono text-xs wrap-anywhere select-text">{membership.newKey}</p>
						<Button variant="outline" size="sm" class="justify-self-start" onclick={() => askAccept(membership)}>Accept the new key…</Button>
					</div>
				{:else if membership?.problem}
					<p class="text-sm wrap-anywhere" role="status">{membership.problem}</p>
				{/if}
				{#if membership?.oldKey}<p class="text-muted-foreground text-xs wrap-anywhere select-text">Key: <span class="font-mono">{membership.oldKey}</span></p>{/if}
				<Internet account={account.id} org={o.id} offered={!!view.server.relay} />
				<Collapsible.Content><OrganizationMembers account={account.id} id={o.id} onleft={load} /></Collapsible.Content>
			</Collapsible.Root>
		{:else}
			<p class="text-muted-foreground text-sm">You are not in an organization on this server yet. Ask for an invitation.</p>
		{/each}

		{#if view.me.operator || view.me.claimable}<Operator account={account.id} claimable={!view.me.operator} onclaimed={load} />{/if}

		<Collapsible.Root>
			<div class="flex items-center gap-3">
				<p class="min-w-0 flex-1 text-sm">Your devices <span class="text-muted-foreground">· {devices.length}</span></p>
				<Collapsible.Trigger>
					{#snippet child({ props })}<Button {...props} variant="outline" size="sm" aria-label="Your devices">Show</Button>{/snippet}
				</Collapsible.Trigger>
			</div>
			<Collapsible.Content class="pt-2">
				<ul class="grid gap-2" aria-label="Your devices">
					{#each devices as d (d.id)}
						<li class="flex items-center gap-3 text-sm">
							<div class="min-w-0 flex-1">
								<p class="truncate">{d.name}{d.this ? ' (this computer)' : ''}</p>
								<p class="text-muted-foreground">{d.system} · added {date(d.added)} · last seen {date(d.seen)}</p>
							</div>
							{#if !d.this}<Button variant="outline" size="sm" aria-label="Remove {d.name}" onclick={() => askRevoke(d)}>Remove…</Button>{/if}
						</li>
					{/each}
				</ul>
			</Collapsible.Content>
		</Collapsible.Root>

		<p class="text-muted-foreground text-xs wrap-anywhere">
			FoxTerm Server {view.server.release} · signs in with {view.server.provider}
			{#if source}· <button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(source)}>source code</button>{/if}
		</p>
	</div>
{:else if !error}
	<p class="text-muted-foreground text-sm" role="status">Loading…</p>
{/if}

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
