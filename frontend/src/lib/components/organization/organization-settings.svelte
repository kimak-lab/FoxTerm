<script lang="ts">
	import { untrack } from 'svelte';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Account, AccountView } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import AccountDetails from '#lib/components/organization/account-details.svelte';
	import Join from '#lib/components/organization/join.svelte';
	import OrganizationPanel from '#lib/components/organization/organization-panel.svelte';
	import SignIn from '#lib/components/organization/sign-in.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { keyOf } from '#lib/domain/focus.ts';
	import { lockWarning } from '#lib/domain/lock.ts';
	import { hostOf, labelOf } from '#lib/domain/organizations.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let question = $state.raw<Question>();
	let joining = $state(false);
	/** The server to sign in to, or empty for one that the user enters. */
	let signingIn = $state<string>();

	/** What each server has said about the user, by account. */
	let looked = $state.raw<Record<string, { view?: AccountView; error?: string }>>({});
	const latest: Record<string, number> = {};

	async function load(id: string) {
		const turn = (latest[id] = (latest[id] ?? 0) + 1);
		try {
			const view = await OrganizationsService.Look(id);
			if (turn === latest[id]) looked = { ...looked, [id]: { view } };
		} catch (e) {
			if (turn === latest[id]) looked = { ...looked, [id]: { view: looked[id]?.view, error: errorText(e) } };
		}
	}

	// Only changes when somebody signs in or out, not each time that the accounts are read again.
	const signedIn = $derived(
		organizations.accounts
			.filter((a) => !a.signedOut)
			.map((a) => a.id)
			.join(' ')
	);

	$effect(() => {
		const ids = signedIn ? signedIn.split(' ') : [];
		untrack(() => {
			looked = Object.fromEntries(Object.entries(looked).filter(([id]) => ids.includes(id)));
			for (const id of ids) if (!looked[id]) void load(id);
		});
	});

	const all = $derived(
		organizations.accounts.flatMap((account) => {
			const view = account.signedOut ? undefined : looked[account.id]?.view;
			return (view?.me.organizations ?? [])
				.filter((o) => o.member)
				.map((org) => ({ key: keyOf({ account: account.id, org: org.id }), account, org, relay: !!view?.server.relay }));
		})
	);
	const problems = $derived(organizations.accounts.filter((a) => !a.signedOut && looked[a.id]?.error));
	const loading = $derived(organizations.accounts.some((a) => !a.signedOut && !looked[a.id]));

	let selected = $state('');
	// At first the one that the window shows.
	const current = $derived(all.find((o) => o.key === selected) ?? all.find((o) => o.key === keyOf(organizations.focus)) ?? all[0]);
	const attention = (account: string, org: string) => organizations.memberships.some((m) => m.account === account && m.org === org && (m.newKey || m.problem));

	/** What happens to the chats with bots that the server has. */
	function botsOf(a: Account): Partial<Question> {
		const { sync } = bots;
		if (!sync?.on || sync.account !== a.id) return {};
		const unsent = sync.unsent ? ` ${tn(sync.unsent, '{count} chat is only on this computer, and stays.', '{count} chats are only on this computer, and stay.')}` : '';
		return { option: `${t('Also delete the chats with bots on this computer that the server has.')}${unsent}` };
	}

	function askSignOut(a: Account) {
		question = {
			title: t('Sign out of {server}?', { server: hostOf(a.address) }),
			description: `${t('You stay a member of your organizations there. You can sign in again.')}${lockWarning(organizations.accounts, organizations.memberships, { account: a.id })}`,
			action: t('Sign out'),
			...botsOf(a),
			run: async (remove) => {
				try {
					await OrganizationsService.SignOut(a.id, remove);
				} catch (e) {
					askForget(a, errorText(e));
				}
			}
		};
	}

	function askForget(a: Account, problem?: string) {
		const next: Question = {
			title: t('Remove {server} from this computer?', { server: hostOf(a.address) }),
			description: t('The server is not told. It lists this computer until you remove it there from another device.'),
			action: t('Remove'),
			problem,
			...botsOf(a),
			run: (remove) => OrganizationsService.Forget(a.id, remove)
		};
		// After the question that is closing now.
		setTimeout(() => (question = next));
	}
</script>

<div class="grid gap-8">
	<header class="grid gap-3">
		<div class="grid gap-1">
			<h2 class="text-base font-medium">{t('Organizations')}</h2>
			<p class="text-muted-foreground">
				{t('Work with others through a server that you or your organization runs. FoxTerm talks to a server only after you sign in to it, and agents cannot use this.')}
			</p>
		</div>
		<div class="flex flex-wrap gap-2">
			<Button variant={organizations.accounts.length ? 'outline' : 'default'} onclick={() => (joining = true)}>{t('Join with an invitation')}</Button>
			<Button variant="outline" onclick={() => (signingIn = '')}>{t('Sign in to a server')}</Button>
		</div>
	</header>

	{#if organizations.error}<p class="text-destructive wrap-anywhere" role="alert">{organizations.error}</p>{/if}

	{#each problems as a (a.id)}
		<div class="bg-destructive/10 flex flex-wrap items-center gap-3 rounded-lg px-3 py-2">
			<p class="text-destructive min-w-0 flex-1 wrap-anywhere" role="alert">{hostOf(a.address)}: {looked[a.id]?.error}</p>
			<Button variant="outline" size="sm" onclick={() => load(a.id)}>{t('Try again')}</Button>
		</div>
	{/each}

	{#if !organizations.accounts.length}
		<div class="grid gap-2 rounded-lg border border-dashed px-4 py-4">
			<p class="font-medium">{t('You are not signed in to a server.')}</p>
			<ul class="text-muted-foreground grid list-disc gap-1 pl-5">
				{#each [{ text: t('Has your email address been invited, or are you a member already? Select {button}.'), button: t('Sign in to a server') }, { text: t('Has somebody sent you a link? Select {button}.'), button: t('Join with an invitation') }] as hint (hint.button)}
					{const [before, after] = $derived(hint.text.split('{button}'))}
					<li>{before}<strong class="text-foreground font-medium">{hint.button}</strong>{after}</li>
				{/each}
			</ul>
		</div>
	{:else}
		<div class="grid gap-4">
			{#if all.length > 1}
				<div class="grid gap-2 sm:grid-cols-2" role="group" aria-label={t('Choose an organization')}>
					{#each all as o (o.key)}
						<button
							type="button"
							aria-pressed={o.key === current?.key}
							class={cn(
								'hover:bg-muted/50 focus-visible:ring-ring/50 grid gap-1 rounded-lg border px-3 py-2 text-left outline-none focus-visible:ring-[3px]',
								o.key === current?.key && 'border-primary bg-muted/50'
							)}
							onclick={() => (selected = o.key)}
						>
							<span class="flex items-center gap-2">
								<span class="min-w-0 flex-1 truncate font-medium">{o.org.name}</span>
								<Badge variant="outline">{labelOf(o.org.role)}</Badge>
							</span>
							<span class="text-muted-foreground truncate text-xs">{hostOf(o.account.address)}</span>
							{#if attention(o.account.id, o.org.id)}<span class="text-xs text-amber-600 dark:text-amber-400">{t('Needs your attention')}</span>{/if}
						</button>
					{/each}
				</div>
			{/if}
			{#if current}
				{#key current.key}
					<OrganizationPanel account={current.account} org={current.org} relay={current.relay} onleft={() => load(current.account.id)} />
				{/key}
			{:else if loading}
				<p class="text-muted-foreground" role="status">{t('Loading…')}</p>
			{:else if signedIn && !problems.length}
				<p class="text-muted-foreground rounded-lg border border-dashed px-4 py-4">{t('You are not in an organization yet. Ask for an invitation.')}</p>
			{/if}
		</div>

		<section class="grid gap-3" aria-label={t('Servers')}>
			<h3 class="font-medium">{t('Servers')}</h3>
			{#each organizations.accounts as a (a.id)}
				<AccountDetails
					account={a}
					view={looked[a.id]?.view}
					onsignin={() => (signingIn = a.address)}
					onsignout={() => askSignOut(a)}
					onforget={() => askForget(a)}
					onchange={() => load(a.id)}
				/>
			{/each}
		</section>
	{/if}
</div>

{#if joining}<Join onclose={() => (joining = false)} onjoined={() => Object.keys(looked).forEach((id) => void load(id))} />{/if}
{#if signingIn !== undefined}<SignIn address={signingIn || undefined} onclose={() => (signingIn = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
