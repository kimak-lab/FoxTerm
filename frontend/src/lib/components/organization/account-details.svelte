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

	const date = (at: string) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' });

	function askRevoke(d: AccountDevice) {
		question = {
			title: `Remove ${d.name}?`,
			description: 'It is signed out of this server at once. To use it again, sign in there again.',
			action: 'Remove device',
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
				{account.signedOut ? 'You are signed out.' : `Signed in as ${account.person.name}${account.person.email ? ` (${account.person.email})` : ''}`}
			</p>
		</div>
		{#if account.signedOut}
			<Button size="sm" onclick={onsignin}>Sign in again</Button>
			<Button variant="outline" size="sm" aria-label="Remove {host}" onclick={onforget}>Remove…</Button>
		{:else}
			<Button variant="outline" size="sm" aria-label="Sign out of {host}" onclick={onsignout}>Sign out…</Button>
		{/if}
	</div>

	{#if shown}
		{#if lonely}<p class="text-muted-foreground">You are not in an organization on this server yet. Ask for an invitation.</p>{/if}

		<div class="grid gap-2 border-t pt-3">
			<div>
				<h5 class="font-medium">Your devices <span class="text-muted-foreground font-normal">· {devices.length}</span></h5>
				<p class="text-muted-foreground text-xs">Signed in to this server with your account. Remove the ones that you do not use anymore.</p>
			</div>
			<ul class="divide-y rounded-lg border" aria-label="Your devices">
				{#each devices as d (d.id)}
					<li class="flex items-center gap-3 px-3 py-2">
						<span class="bg-muted flex size-8 shrink-0 items-center justify-center rounded-full" aria-hidden="true"><LaptopIcon class="size-4" /></span>
						<div class="min-w-0 flex-1">
							<p class="flex items-center gap-2">
								<span class="truncate font-medium">{d.name}</span>
								{#if d.this}<Badge variant="secondary">This computer</Badge>{/if}
							</p>
							<p class="text-muted-foreground text-xs">{systemLabel(d.system)} · {d.this ? '' : `last seen ${date(d.seen)} · `}added {date(d.added)}</p>
						</div>
						{#if !d.this}<Button variant="outline" size="sm" aria-label="Remove {d.name}" onclick={() => askRevoke(d)}>Remove…</Button>{/if}
					</li>
				{/each}
			</ul>
		</div>

		{#if shown.me.operator || shown.me.claimable}<Operator account={account.id} claimable={!shown.me.operator} onclaimed={onchange} />{/if}

		<p class="text-muted-foreground text-xs wrap-anywhere">
			FoxTerm Server {shown.server.release} · signs in with {shown.server.provider}
			{#if source}· <button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(source)}>source code</button>{/if}
		</p>
	{/if}
</section>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
