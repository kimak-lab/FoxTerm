<script lang="ts">
	import ServerIcon from '@lucide/svelte/icons/server';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Account } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import AccountDetails from '#lib/components/organization/account-details.svelte';
	import Join from '#lib/components/organization/join.svelte';
	import SignIn from '#lib/components/organization/sign-in.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { lockWarning } from '#lib/domain/lock.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';

	let question = $state.raw<Question>();
	let joining = $state(false);
	/** The server to sign in to, or empty for one that the user enters. */
	let signingIn = $state<string>();
	const shown: Record<string, AccountDetails | undefined> = $state({});

	function askSignOut(a: Account) {
		question = {
			title: `Sign out of ${hostOf(a.address)}?`,
			description: `You stay a member of your organizations there. You can sign in again.${lockWarning(organizations.accounts, organizations.memberships, { account: a.id })}`,
			action: 'Sign out',
			run: async () => {
				try {
					await OrganizationsService.SignOut(a.id);
				} catch (e) {
					askForget(a, errorText(e));
				}
			}
		};
	}

	function askForget(a: Account, problem?: string) {
		const next: Question = {
			title: `Remove ${hostOf(a.address)} from this computer?`,
			description: 'The server is not told. It lists this computer until you remove it there from another device.',
			action: 'Remove',
			problem,
			run: () => OrganizationsService.Forget(a.id)
		};
		// After the question that is closing now.
		setTimeout(() => (question = next));
	}
</script>

<Field.Set>
	<Field.Legend>Organizations</Field.Legend>
	<Field.Description>
		Work with others through a server that you or your organization runs. FoxTerm talks to a server only after you sign in to it, and agents cannot use this.
	</Field.Description>
	{#if organizations.error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{organizations.error}</p>{/if}
	<div class="grid gap-6">
		{#each organizations.accounts as a (a.id)}
			<section class="grid gap-3" aria-label={hostOf(a.address)}>
				<div class="flex flex-wrap items-center gap-3">
					<ServerIcon class="text-muted-foreground size-4 shrink-0" />
					<div class="min-w-0 flex-1 basis-48 text-sm">
						<h3 class="truncate font-medium">{hostOf(a.address)}</h3>
						<p class="text-muted-foreground wrap-anywhere">{a.signedOut ? 'You are signed out.' : `${a.person.name}${a.person.email ? ` (${a.person.email})` : ''}`}</p>
					</div>
					{#if a.signedOut}
						<Button size="sm" onclick={() => (signingIn = a.address)}>Sign in again</Button>
						<Button variant="outline" size="sm" aria-label="Remove {hostOf(a.address)}" onclick={() => askForget(a)}>Remove…</Button>
					{:else}
						<Button variant="outline" size="sm" aria-label="Sign out of {hostOf(a.address)}" onclick={() => askSignOut(a)}>Sign out…</Button>
					{/if}
				</div>
				{#if !a.signedOut}<AccountDetails account={a} bind:this={shown[a.id]} />{/if}
			</section>
		{:else}
			<p class="text-muted-foreground text-sm">You are not signed in to a server.</p>
		{/each}
		<div class="flex flex-wrap gap-2">
			<Button variant="outline" onclick={() => (joining = true)}>Join with an invitation</Button>
			<Button variant="outline" onclick={() => (signingIn = '')}>Sign in to a server</Button>
		</div>
	</div>
</Field.Set>

{#if joining}<Join onclose={() => (joining = false)} onjoined={() => Object.values(shown).forEach((s) => void s?.load())} />{/if}
{#if signingIn !== undefined}<SignIn address={signingIn || undefined} onclose={() => (signingIn = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
