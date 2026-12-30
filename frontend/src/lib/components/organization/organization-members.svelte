<script lang="ts">
	import EllipsisIcon from '@lucide/svelte/icons/ellipsis';
	import { OrganizationsService, Role } from '#lib/infra/backend.ts';
	import type { AccountDevice, Invitation, MemberInfo, OrganizationDetails } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import Confirm from '#lib/components/common/confirm.svelte';
	import InvitationLink from '#lib/components/organization/invitation-link.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { lockWarning } from '#lib/domain/lock.ts';
	import { invites, isLastOwner, labelOf, mayChangeRole, mayRemove, newDevice, roleLabel, roleText, systemLabel, type Role as RoleName } from '#lib/domain/organizations.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';

	interface Props {
		account: string;
		details: OrganizationDetails;
		onchange: () => Promise<unknown>;
		/** The user is not in it anymore. */
		onleft: () => void;
	}

	let { account, details, onchange, onleft }: Props = $props();

	let error = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();
	let made = $state.raw<Invitation>();
	let email = $state('');
	let role = $state<string>('member');
	let devices = $state.raw<{ member: string; list: AccountDevice[] }>();

	const mine = $derived(details.role);
	const members = $derived(details.list ?? []);
	const pending = $derived(details.invitations ?? []);
	const roles = $derived(invites(mine).map((value) => ({ value, label: roleLabel[value] })));
	const everyRole = invites('owner').map((value) => ({ value, label: roleLabel[value] }));

	const date = (at: string) => new Date(at).toLocaleDateString([], { dateStyle: 'medium' });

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
			await onchange();
		});

	function invite(e: SubmitEvent) {
		e.preventDefault();
		made = undefined;
		void change(async () => {
			made = (await OrganizationsService.Invite(account, details.id, { email: email.trim(), role: role as Role })) ?? undefined;
			email = '';
		});
	}

	function askRemove(m: MemberInfo) {
		const self = m.id === details.member;
		const warning = lockWarning(organizations.accounts, organizations.memberships, { account, org: details.id });
		question = {
			title: self ? `Leave ${details.name}?` : `Remove ${m.name}?`,
			description: self ? `You can only come back with a new invitation.${warning}` : `${m.email} can only come back with a new invitation. What they have already seen or copied cannot be taken back.`,
			action: self ? 'Leave' : 'Remove member',
			run: async () => {
				await OrganizationsService.RemoveMember(account, details.id, m.id);
				if (self) onleft();
				else await onchange();
			}
		};
	}

	function askRole(m: MemberInfo, next: string) {
		if (next === (m.role as string)) return;
		question = {
			title: `Make ${m.name} ${labelOf(next)}?`,
			description: roleText[next as RoleName],
			action: 'Change role',
			run: async () => {
				await OrganizationsService.SetRole(account, details.id, m.id, next as Role);
				await onchange();
			}
		};
	}

	const toggleDevices = (m: MemberInfo) =>
		devices?.member === m.id
			? (devices = undefined)
			: attempt(async () => (devices = { member: m.id, list: (await OrganizationsService.MemberDevices(account, details.id, m.id)) ?? [] }));
</script>

<div class="grid gap-4">
	{#if roles.length}
		<form class="bg-muted/30 grid gap-2 rounded-lg border px-3 py-3" onsubmit={invite}>
			<h4 class="font-medium">Invite someone</h4>
			<div class="flex flex-wrap items-center gap-2">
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
				<Button type="submit" disabled={busy}>Invite</Button>
			</div>
			<p class="text-muted-foreground text-xs">
				{roleLabel[role as RoleName]}: {roleText[role as RoleName]} They join by signing in to this server with this address.
			</p>
		</form>
	{/if}
	{#if made}<InvitationLink invitation={made} />{/if}
	{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}

	{#if pending.length}
		<div class="grid gap-2">
			<h4 class="font-medium">Invited, not joined yet <span class="text-muted-foreground font-normal">· {pending.length}</span></h4>
			<ul class="divide-y rounded-lg border border-dashed" aria-label="Invitations to {details.name}">
				{#each pending as i (i.id)}
					<li class="flex flex-wrap items-center gap-2 px-3 py-2">
						<div class="min-w-0 flex-1 basis-48">
							<p class="wrap-anywhere">{i.email} · {labelOf(i.role)}</p>
							{#if i.waiting}
								<p class="text-amber-600 wrap-anywhere dark:text-amber-400">
									{i.waiting.name}{i.waiting.email && ` (${i.waiting.email})`} from {i.waiting.provider} waits. Nobody has confirmed this address: ask them another way whether it is them.
								</p>
							{:else if i.directory}
								<p class="text-muted-foreground text-xs">In the directory of the company</p>
							{:else}
								<p class="text-muted-foreground text-xs">Invited until {date(i.expires)}</p>
							{/if}
						</div>
						{#if i.waiting}
							<Button size="sm" disabled={busy} aria-label="Let {i.waiting.name} in" onclick={() => change(() => OrganizationsService.Approve(account, details.id, i.id))}>Let in</Button>
						{/if}
						<Button
							variant="outline"
							size="sm"
							disabled={busy}
							aria-label="{i.waiting ? 'Refuse' : 'Cancel the invitation of'} {i.email}"
							onclick={() => change(() => OrganizationsService.CancelInvitation(account, details.id, i.id))}
						>
							{i.waiting ? 'Refuse' : 'Cancel'}
						</Button>
					</li>
				{/each}
			</ul>
		</div>
	{/if}

	<ul class="divide-y rounded-lg border" aria-label="Members of {details.name}">
		{#each members as m (m.id)}
			{const self = $derived(m.id === details.member)}
			{const last = $derived(isLastOwner(details, m))}
			{const seesDevices = $derived(invites(mine).length > 0 || self)}
			{const removable = $derived((self || mayRemove(mine, m)) && !last)}
			<li class="flex flex-wrap items-center gap-3 px-3 py-2">
				<span class="bg-muted flex size-8 shrink-0 items-center justify-center rounded-full font-medium uppercase" aria-hidden="true">{Array.from(m.name || m.email)[0]}</span>
				<div class="min-w-0 flex-1 basis-40">
					<p class="truncate font-medium">{m.name}{self ? ' (you)' : ''}</p>
					<p class="text-muted-foreground wrap-anywhere">{m.email}</p>
					<p class="text-muted-foreground text-xs">
						Joined {date(m.joined)} · {m.devices === 1 ? '1 device' : `${m.devices} devices`}
						{#if newDevice(m, Date.now())}<Badge variant="secondary">New device on {date(m.newestDevice ?? '')}</Badge>{/if}
					</p>
					{#if self && last && members.length > 1}
						<p class="text-muted-foreground text-xs">You are the only Owner. To leave, first make someone else an Owner.</p>
					{/if}
				</div>
				{#if mayChangeRole(mine) && !last}
					<Select.Root type="single" items={everyRole} bind:value={() => m.role as string, (next) => askRole(m, next)}>
						<Select.Trigger size="sm" aria-label="Role of {m.name}"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each everyRole as r (r.value)}<Select.Item {...r} />{/each}
						</Select.Content>
					</Select.Root>
				{:else}
					<Badge variant="outline">{labelOf(m.role)}</Badge>
				{/if}
				{#if seesDevices || removable}
					<DropdownMenu.Root>
						<DropdownMenu.Trigger>
							{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label="Actions for {m.name}" title="Actions"><EllipsisIcon /></Button>{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="w-48">
							{#if seesDevices}
								<DropdownMenu.Item onSelect={() => toggleDevices(m)}>{devices?.member === m.id ? 'Hide devices' : 'Show devices'}</DropdownMenu.Item>
							{/if}
							{#if removable}
								<DropdownMenu.Item variant="destructive" onSelect={() => askRemove(m)}>{self ? 'Leave organization…' : 'Remove member…'}</DropdownMenu.Item>
							{/if}
						</DropdownMenu.Content>
					</DropdownMenu.Root>
				{:else}
					<!-- Keeps the roles of all rows in one column. -->
					<span class="size-7 shrink-0"></span>
				{/if}
				{#if devices?.member === m.id}
					<ul class="text-muted-foreground bg-muted/50 grid basis-full gap-1 rounded-md px-3 py-2 text-xs" aria-label="Devices of {m.name}">
						{#each devices.list as d (d.id)}
							<li class="wrap-anywhere">{d.name} ({systemLabel(d.system)}) · added {date(d.added)} · last seen {date(d.seen)}</li>
						{:else}
							<li>No devices</li>
						{/each}
					</ul>
				{/if}
			</li>
		{/each}
	</ul>
</div>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
