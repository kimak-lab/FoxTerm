<script lang="ts">
	import { OrganizationsService, Role } from '#lib/infra/backend.ts';
	import type { AccountDevice, Invitation, MemberInfo, OrganizationDetails } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import InvitationLink from '#lib/components/organization/invitation-link.svelte';
	import DirectoryState from '#lib/components/organization/organization-directory.svelte';
	import Groups from '#lib/components/organization/organization-groups.svelte';
	import Log from '#lib/components/organization/organization-log.svelte';
	import PolicyRules from '#lib/components/organization/organization-policy.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { lockWarning } from '#lib/domain/lock.ts';
	import { invites, isLastOwner, labelOf, mayChangeRole, mayRemove, newDevice, roleLabel, roleText } from '#lib/domain/organizations.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';

	interface Props {
		account: string;
		id: string;
		/** The user is not in it anymore. */
		onleft: () => void;
	}

	let { account, id, onleft }: Props = $props();

	let details = $state.raw<OrganizationDetails>();
	let error = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	let made = $state.raw<Invitation>();
	let email = $state('');
	let role = $state<string>('member');
	let devices = $state.raw<{ member: string; list: AccountDevice[] }>();

	const mine = $derived(details?.role);
	const warning = $derived(lockWarning(organizations.accounts, organizations.memberships, { account, org: id }));
	const members = $derived(details?.list ?? []);
	const pending = $derived(details?.invitations ?? []);
	const roles = $derived(invites(mine).map((value) => ({ value, label: roleLabel[value] })));
	const everyRole = invites('owner').map((value) => ({ value, label: roleLabel[value] }));

	const date = (at: string) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' });

	let latest = 0;
	async function load() {
		const turn = ++latest;
		const next = await OrganizationsService.Organization(account, id);
		if (turn === latest) details = next;
	}

	$effect(() => void attempt(load));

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

	const change = (action: () => Promise<unknown>) =>
		attempt(async () => {
			await action();
			await load();
		});

	function invite(e: SubmitEvent) {
		e.preventDefault();
		made = undefined;
		void change(async () => {
			made = (await OrganizationsService.Invite(account, id, { email: email.trim(), role: role as Role })) ?? undefined;
			email = '';
		});
	}

	function askRemove(m: MemberInfo) {
		const self = m.id === details?.member;
		question = {
			title: self ? `Leave ${details?.name}?` : `Remove ${m.name}?`,
			description: self ? `You can only come back with a new invitation.${warning}` : `${m.email} can only come back with a new invitation. What they have already seen or copied cannot be taken back.`,
			action: self ? 'Leave' : 'Remove member',
			run: async () => {
				await OrganizationsService.RemoveMember(account, id, m.id);
				if (self) onleft();
				else await load();
			}
		};
	}

	function askRole(m: MemberInfo, next: string) {
		if (next === (m.role as string)) return;
		question = {
			title: `Make ${m.name} ${labelOf(next)}?`,
			description: roleText[next as keyof typeof roleText],
			action: 'Change role',
			run: async () => {
				await OrganizationsService.SetRole(account, id, m.id, next as Role);
				await load();
			}
		};
	}

	function askDelete() {
		question = {
			title: `Delete ${details?.name}?`,
			description: `Everybody loses their membership at once. This cannot be undone.${warning}`,
			action: 'Delete organization',
			run: async () => {
				await OrganizationsService.DeleteOrganization(account, id);
				onleft();
			}
		};
	}

	const toggleDevices = (m: MemberInfo) =>
		devices?.member === m.id
			? (devices = undefined)
			: attempt(async () => (devices = { member: m.id, list: (await OrganizationsService.MemberDevices(account, id, m.id)) ?? [] }));
</script>

<div class="grid gap-3">
	{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	{#if !details}
		{#if !error}<p class="text-muted-foreground text-sm" role="status">Loading…</p>{/if}
	{:else}
		<!-- Others can do nothing about it. -->
		{#if details.review && mine === 'owner'}
			<div class="grid gap-2 rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
				<p>
					This server was restored from a backup. Members, roles, and devices that were removed or changed after the backup are as they were before. Look at the whole
					list, and remove who should not be here.
				</p>
				<Button variant="outline" size="sm" class="justify-self-start" disabled={busy} onclick={() => change(() => OrganizationsService.Reviewed(account, id))}>
					I have checked the list
				</Button>
			</div>
		{/if}

		<ul class="grid gap-2" aria-label="Members of {details.name}">
			{#each members as m (m.id)}
				<li class="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
					<div class="min-w-0 flex-1 basis-48">
						<p class="truncate font-medium">{m.name}{m.id === details.member ? ' (you)' : ''}</p>
						<p class="text-muted-foreground wrap-anywhere">{m.email}</p>
						<p class="text-muted-foreground">
							Joined {date(m.joined)} · {m.devices === 1 ? '1 device' : `${m.devices} devices`}
							{#if newDevice(m, Date.now())}<Badge variant="secondary">New device on {date(m.newestDevice ?? '')}</Badge>{/if}
						</p>
					</div>
					{#if mayChangeRole(mine) && !isLastOwner(details, m)}
						<Select.Root type="single" items={everyRole} bind:value={() => m.role as string, (next) => askRole(m, next)}>
							<Select.Trigger size="sm" aria-label="Role of {m.name}"><Select.Value /></Select.Trigger>
							<Select.Content>
								{#each everyRole as r (r.value)}<Select.Item {...r} />{/each}
							</Select.Content>
						</Select.Root>
					{:else}
						<Badge variant="outline">{labelOf(m.role)}</Badge>
					{/if}
					{#if invites(mine).length || m.id === details.member}
						<Button variant="outline" size="sm" aria-label="Devices of {m.name}" aria-expanded={devices?.member === m.id} onclick={() => toggleDevices(m)}>Devices</Button>
					{/if}
					{#if (m.id === details.member || mayRemove(mine, m)) && !isLastOwner(details, m)}
						<Button variant="outline" size="sm" aria-label={m.id === details.member ? `Leave ${details.name}` : `Remove ${m.name}`} onclick={() => askRemove(m)}>
							{m.id === details.member ? 'Leave…' : 'Remove…'}
						</Button>
					{/if}
					{#if devices?.member === m.id}
						<ul class="text-muted-foreground grid basis-full gap-1 border-t pt-2" aria-label="Devices of {m.name}">
							{#each devices.list as d (d.id)}
								<li class="wrap-anywhere">{d.name} ({d.system}) · added {date(d.added)} · last seen {date(d.seen)}</li>
							{:else}
								<li>No devices</li>
							{/each}
						</ul>
					{/if}
				</li>
			{/each}
		</ul>

		{#if pending.length}
			<ul class="grid gap-2" aria-label="Invitations to {details.name}">
				{#each pending as i (i.id)}
					<li class="flex flex-wrap items-center gap-2 rounded-lg border border-dashed px-3 py-2 text-sm">
						<div class="min-w-0 flex-1 basis-48">
							<p class="wrap-anywhere">{i.email} · {labelOf(i.role)}</p>
							{#if i.waiting}
								<p class="wrap-anywhere">
									{i.waiting.name}{i.waiting.email && ` (${i.waiting.email})`} from {i.waiting.provider} waits. Nobody has confirmed this address: ask them another way whether it is them.
								</p>
							{:else if i.directory}
								<p class="text-muted-foreground">In the directory of the company</p>
							{:else}
								<p class="text-muted-foreground">Invited until {date(i.expires)}</p>
							{/if}
						</div>
						{#if i.waiting}
							<Button size="sm" disabled={busy} aria-label="Let {i.waiting.name} in" onclick={() => change(() => OrganizationsService.Approve(account, id, i.id))}>Let in</Button>
						{/if}
						<Button
							variant="outline"
							size="sm"
							disabled={busy}
							aria-label="{i.waiting ? 'Refuse' : 'Cancel the invitation of'} {i.email}"
							onclick={() => change(() => OrganizationsService.CancelInvitation(account, id, i.id))}
						>
							{i.waiting ? 'Refuse' : 'Cancel'}
						</Button>
					</li>
				{/each}
			</ul>
		{/if}

		{#if roles.length}
			<form class="flex flex-wrap items-center gap-2" onsubmit={invite}>
				<Input
					type="email"
					required
					class="min-w-0 flex-1 basis-48"
					bind:value={email}
					autocomplete="off"
					spellcheck="false"
					placeholder="name@example.com"
					aria-label="Email address to invite to {details.name}"
				/>
				{#if roles.length > 1}
					<Select.Root type="single" items={roles} bind:value={role}>
						<Select.Trigger aria-label="Role of who is invited"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each roles as r (r.value)}<Select.Item {...r} />{/each}
						</Select.Content>
					</Select.Root>
				{/if}
				<Button type="submit" variant="outline" disabled={busy}>Invite</Button>
			</form>
		{/if}
		{#if made}<InvitationLink invitation={made} />{/if}
		<Groups {account} {details} onchange={load} />
		<PolicyRules {account} {details} onchange={load} />
		<Log {account} {details} />
		{#if mine === 'owner'}
			<DirectoryState {account} {details} onchange={load} />
			<Button variant="outline" size="sm" class="text-destructive justify-self-start" onclick={askDelete}>Delete organization…</Button>
		{/if}
	{/if}
</div>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
