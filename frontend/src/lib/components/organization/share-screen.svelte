<script lang="ts">
	import { OrganizationsService, RemoteAccessService, ScreenKind as Kind } from '#lib/infra/backend.ts';
	import type { MemberInfo, Membership, Policy } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { candidates, expiryHours, sameName, SCREEN_HOURS, screenHoursLabel } from '#lib/domain/sharing.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { screenSharing } from '#lib/state/screen-sharing.svelte.ts';

	let { setUp, onclose }: { setUp: boolean; onclose: (shared: boolean) => void } = $props();

	const uid = $props.id();
	let members = $state.raw<MemberInfo[]>();
	let policy = $state.raw<Policy>();
	let unknown = $state(false);
	let error = $state('');
	let busy = $state(false);
	let person = $state('');
	let hours = $state(String(SCREEN_HOURS[0]));
	let control = $state(false);
	/** The name of the person, typed by the user to give control. */
	let typed = $state('');

	const keyOf = (m: Membership) => `${m.account} ${m.org}`;
	const orgs = $derived(organizations.memberships.map((m) => ({ value: keyOf(m), label: `${m.name} · ${hostOf(m.address)}` })));
	let chosen = $state('');
	const org = $derived(organizations.memberships.find((m) => keyOf(m) === chosen) ?? organizations.memberships[0]);
	const orgKey = $derived(org && keyOf(org));
	const people = $derived((members ?? []).map((m) => ({ value: m.id, label: m.email ? `${m.name} (${m.email})` : m.name })));
	const member = $derived(members?.find((m) => m.id === person));
	const lengths = SCREEN_HOURS.map((h) => ({ value: String(h), label: screenHoursLabel(h) }));
	/** Only full access is as much as the mouse and keyboard. */
	const allowed = $derived(!policy?.maxRole || policy.maxRole === 'full');
	const mayControl = $derived(allowed && setUp);
	const controls = $derived(control && mayControl);
	/** Whoever only watches sees what the user shares, so that has to start now. */
	const starts = $derived(!controls && !screenSharing.now?.byHost);
	const kinds = [{ value: Kind.Monitor as string, label: 'A screen' }, { value: Kind.Window as string, label: 'One window' }];
	let kind = $state<string>(Kind.Monitor);
	const ready = $derived(!!member && !policy?.noScreens && (!controls || sameName(typed, member.name)));

	let turn = 0;
	$effect(() => {
		const mine = ++turn;
		members = policy = undefined;
		unknown = false;
		person = '';
		if (!orgKey) return;
		const [account, organization] = orgKey.split(' ');
		void OrganizationsService.Organization(account, organization).then(
			(o) => {
				if (mine !== turn) return;
				members = candidates(o.list, o.member ?? '');
				policy = o.policy;
			},
			(e) => {
				if (mine !== turn) return;
				unknown = true;
				error = errorText(e);
			}
		);
	});

	async function share(e: SubmitEvent) {
		e.preventDefault();
		if (!ready || !org || !member) return;
		busy = true;
		error = '';
		try {
			if (starts) await RemoteAccessService.ShareScreen(kind as Kind);
			await OrganizationsService.ShareScreen({
				account: org.account,
				org: org.org,
				member: member.id,
				name: member.name,
				email: member.email,
				control: controls,
				typed: controls ? typed : '',
				expires: expiryHours(Number(hours), Date.now())
			});
			onclose(true);
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose(false)}>
	<Dialog.Content class="max-h-[85vh] overflow-y-auto sm:max-w-lg">
		<form class="grid gap-4" onsubmit={share}>
			<Dialog.Header>
				<Dialog.Title class="pr-8">Share the screen with a member</Dialog.Title>
				<Dialog.Description>
					{controls
						? 'They can open the screen of this computer at any time until then, also when you are not here.'
						: 'They see what you share until you stop, or until the time that you choose.'} You let in each of their computers first, after you have compared a code.
				</Dialog.Description>
			</Dialog.Header>
			{#if orgs.length > 1}
				<Field.Field>
					<Field.Label for="{uid}-org">Organization</Field.Label>
					<Select.Root type="single" items={orgs} bind:value={() => orgKey ?? '', (v) => (chosen = v)}>
						<Select.Trigger id="{uid}-org" class="w-full"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each orgs as o (o.value)}<Select.Item {...o} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
			{/if}
			<div class="grid gap-4 sm:grid-cols-[1fr_8rem]">
				<Field.Field>
					<Field.Label for="{uid}-person">Person</Field.Label>
					<Select.Root type="single" items={people} bind:value={() => person, (v) => ((person = v), (typed = ''))} disabled={!people.length}>
						<Select.Trigger id="{uid}-person" class="w-full min-w-0">
							<Select.Value placeholder={unknown ? 'The members are not known' : !members ? 'Loading…' : people.length ? 'Choose a person' : `Nobody else is in ${org?.name ?? 'the organization'} yet`} />
						</Select.Trigger>
						<Select.Content>
							{#each people as p (p.value)}<Select.Item {...p} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
				<Field.Field>
					<Field.Label for="{uid}-hours">For</Field.Label>
					<Select.Root type="single" items={lengths} bind:value={hours}>
						<Select.Trigger id="{uid}-hours" class="w-full"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each lengths as l (l.value)}<Select.Item {...l} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
			</div>
			<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
				They see everything on it: all projects, also those that you do not share, and your messages, mail, and passwords that are shown.
			</p>
			{#if policy?.noScreens}
				<p class="text-sm" role="status">The policy of {org?.name} does not allow sharing screens.</p>
			{:else}
				<Field.Field orientation="horizontal">
					<Field.Content>
						<Field.Label for="{uid}-control">They can use the mouse and keyboard</Field.Label>
						<Field.Description>
							{!allowed
								? `The policy of ${org?.name} does not allow this.`
								: !setUp
									? 'Set up the screen first.'
									: 'You can always take control back. They cannot copy and paste between the computers, or unlock the screen.'}
						</Field.Description>
					</Field.Content>
					<Switch id="{uid}-control" disabled={!mayControl} bind:checked={() => controls, (on) => ((control = on), (typed = ''))} />
				</Field.Field>
				{#if starts}
					<Field.Field>
						<Field.Label for="{uid}-kind">What they see</Field.Label>
						<Select.Root type="single" items={kinds} bind:value={kind}>
							<Select.Trigger id="{uid}-kind" class="w-full"><Select.Value /></Select.Trigger>
							<Select.Content>
								{#each kinds as k (k.value)}<Select.Item {...k} />{/each}
							</Select.Content>
						</Select.Root>
						<Field.Description>You choose which one in a dialog of your desktop. After you stop, your own devices cannot open the screen until you allow it again.</Field.Description>
					</Field.Field>
				{/if}
				{#if controls && member}
					<div class="border-destructive/60 grid gap-2 rounded-lg border px-3 py-2 text-sm">
						<p>{member.name} will be able to do anything on this computer that you can: open and delete your files, use your logins, and install programs.</p>
						<Field.Field>
							<Field.Label for="{uid}-typed"><span>Type <strong class="font-semibold">{member.name}</strong> to give control</span></Field.Label>
							<Input id="{uid}-typed" bind:value={typed} autocomplete="off" spellcheck="false" />
						</Field.Field>
					</div>
				{/if}
			{/if}
			{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={() => onclose(false)}>Cancel</Button>
				<Button type="submit" disabled={busy || !ready}>{busy && starts ? 'Waiting for the dialog…' : 'Share the screen'}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
