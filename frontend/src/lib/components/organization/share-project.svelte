<script lang="ts">
	import { OrganizationsService, type ShareRole } from '#lib/infra/backend.ts';
	import type { Group, MemberInfo, Policy, Project, SessionMode, Share } from '#lib/domain/types.ts';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { keyOf } from '#lib/domain/focus.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { candidates, DEFAULT_DURATION, defaultDuration, durationLabel, durationsUnder, expiry, hasLeft, looseModes, policyText, projectRoleLabel, projectRoleName, projectRoleText, rolesUnder, sameGuest, sameName, shareState, type ProjectRole, watchedBy, wayLabel } from '#lib/domain/sharing.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';
	import { permissionModes } from '#lib/state/labels.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { settings } from '#lib/state/settings.svelte.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	const uid = $props.id();
	// The one that the user has seen when the dialog opened. An agent can move the project meanwhile.
	// svelte-ignore state_referenced_locally
	const { id, path } = project;

	let shares = $state.raw<Share[]>([]);
	let modes = $state.raw<SessionMode[]>([]);
	let members = $state.raw<MemberInfo[]>();
	let groups = $state.raw<Group[]>();
	let policy = $state.raw<Policy>();
	let unknown = $state(false);
	let error = $state('');
	let busy = $state(false);
	/** A member, or "group " and the ID of a group. */
	let person = $state('');
	let role = $state<string>('viewer');
	/** The name of the person, typed by the user to give full access. */
	let typed = $state('');
	let days = $state(String(DEFAULT_DURATION));

	/** A project is only shared with the organization that it belongs to. One without any belongs there after that. */
	const home = $derived(organizations.homeOf(id));
	const possible = $derived(home ? [home] : organizations.memberships);
	const orgs = $derived(possible.map((m) => ({ value: keyOf(m), label: `${m.name} · ${hostOf(m.address)}` })));
	let chosen = $state('');
	const org = $derived(possible.find((m) => keyOf(m) === chosen) ?? home ?? organizations.focus ?? possible[0]);
	const orgKey = $derived(org && keyOf(org));
	const people = $derived([
		...(groups ?? []).map((g) => ({ value: `group ${g.id}`, label: t('{name} (group of {count})', { name: g.name, count: g.members?.length ?? 0 }) })),
		...(members ?? []).map((m) => ({ value: m.id, label: m.email ? `${m.name} (${m.email})` : m.name }))
	]);
	const group = $derived(groups?.find((g) => person === `group ${g.id}`));
	const member = $derived(members?.find((m) => m.id === person));
	const roles = $derived(rolesUnder(policy, !!group));
	const chosenRole = $derived(roles.includes(role as ProjectRole) ? (role as ProjectRole) : roles[roles.length - 1]);
	const lengths = $derived(durationsUnder(policy));
	const durations = $derived(lengths.map((d) => ({ value: String(d), label: durationLabel(d) })));
	const chosenDays = $derived(lengths.includes(Number(days)) ? Number(days) : defaultDuration(chosenRole, lengths));
	const rules = $derived(policyText(policy));
	const ready = $derived(!!(group || member) && (chosenRole !== 'full' || sameName(typed, member?.name ?? '')));
	const loose = $derived(looseModes(modes));

	const modeLabel = (m: SessionMode) => permissionModes(m.kind)?.find((o) => o.value === m.mode)?.label ?? m.mode;
	const nameOf = (s: Share) => (s.email ? `${s.name} (${s.email})` : s.name);
	const orgOf = (s: Share) => organizations.memberships.find((m) => m.account === s.account && m.org === s.org)?.name;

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

	const load = async () => (shares = (await OrganizationsService.Shares(id)) ?? []);

	$effect(() => {
		// Another organization, or something has ended.
		void organizations.shared;
		void OrganizationsService.Shares(id).then(
			(list) => (shares = list ?? []),
			(e) => (error = errorText(e))
		);
	});
	$effect(() => void OrganizationsService.Modes(id).then((list) => (modes = list ?? [])));

	let turn = 0;
	$effect(() => {
		const mine = ++turn;
		members = groups = undefined;
		policy = undefined;
		unknown = false;
		person = '';
		if (!orgKey) return;
		const [account, organization] = orgKey.split(' ');
		void OrganizationsService.Organization(account, organization).then(
			(o) => {
				if (mine !== turn) return;
				members = candidates(o.list, o.member ?? '');
				groups = o.groups ?? [];
				policy = o.policy;
			},
			(e) => {
				if (mine !== turn) return;
				unknown = true;
				error = errorText(e);
			}
		);
	});

	function share(e: SubmitEvent) {
		e.preventDefault();
		if (!ready || !org) return void (error = t('Choose a person or a group.'));
		const who = group ? { member: '', group: group.id, name: group.name, email: '' } : { member: member!.id, group: '', name: member!.name, email: member!.email };
		void attempt(async () => {
			await OrganizationsService.Share({
				account: org.account,
				org: org.org,
				...who,
				role: chosenRole as string as ShareRole,
				typed: chosenRole === 'full' ? typed : '',
				project: id,
				path,
				expires: expiry(chosenDays, Date.now())
			});
			person = typed = '';
			await load();
		});
	}

	function chooseRole(next: string) {
		role = next;
		typed = '';
		days = String(defaultDuration(next, lengths));
	}

	const stop = (s: Share) =>
		attempt(async () => {
			await OrganizationsService.Unshare(s.account, s.org, s.member, s.group ?? '', id);
			await load();
		});
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="max-h-[85vh] overflow-y-auto sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{t('Share {name}', { name: project.name })}</Dialog.Title>
			<Dialog.Description>
				{t('Let members of your organization see the terminals of this project, from the same network or VPN, or over the internet if you have allowed that in Settings > Organizations.')}
			</Dialog.Description>
		</Dialog.Header>

		{#if !settings.current.remoteAccess}
			{const [before, after] = $derived(t('Nobody can connect yet: turn on {switch} in Settings > Remote access.').split('{switch}'))}
			<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
				{before}<strong class="font-medium">{t('Let your other computers connect')}</strong>{after}
			</p>
		{/if}

		{#if shares.length}
			<ul class="grid gap-2" aria-label={t('{name} is shared with', { name: project.name })}>
				{#each shares as s (`${s.account} ${s.org} ${s.member} ${s.group}`)}
					{const watched = $derived(watchedBy(s, organizations.guests, project.terminals ?? []))}
					{const left = $derived(hasLeft(s, org, members, groups))}
					{const connections = $derived(organizations.guests.filter((g) => sameGuest(g, s)))}
					<li class="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
						<div class="min-w-0 flex-1 basis-48">
							<p class="font-medium wrap-anywhere">{nameOf(s)}{s.group ? ` ${t('(group)')}` : ''}</p>
							<p class="text-muted-foreground wrap-anywhere">
								{orgOf(s) ? `${orgOf(s)} · ` : ''}{shareState(s, left, formatDateTime(s.until))}
							</p>
							{#if s.now !== s.role && !s.over && !left}
								<p class="wrap-anywhere">
									{orgOf(s)
										? t('You chose {role}. The policy of {organization} allows less.', { role: projectRoleName(s.role as string), organization: orgOf(s) ?? '' })
										: t('You chose {role}. The policy of the organization allows less.', { role: projectRoleName(s.role as string) })}
								</p>
							{/if}
							{#if s.moved && !left}<p class="wrap-anywhere">{t('The project was in another folder then, so this is off. Share it again if they may see this one too.')}</p>{/if}
							{#each connections.filter((g) => g.relayed) as g (g.device)}<p class="wrap-anywhere">{g.computer ? t('Code of {computer}:', { computer: g.computer }) : t('Code of their computer:')} <span class="font-mono select-text">{g.code}</span></p>{/each}
							{#if watched.length}<p class="wrap-anywhere">{t('Watching {names}', { names: watched.join(', ') })}</p>{/if}
						</div>
						{#if connections.length && !s.over && !s.moved}<Badge variant="secondary">{wayLabel(connections.find((g) => g.relayed && !g.direct) ?? connections.find((g) => g.relayed) ?? connections[0])}</Badge>{/if}
						<Button variant="outline" size="sm" disabled={busy} aria-label={s.over || left ? t('Remove {name}', { name: s.name }) : t('Stop sharing with {name}', { name: s.name })} onclick={() => stop(s)}>{s.over || left ? t('Remove') : t('Stop')}</Button>
					</li>
				{/each}
			</ul>
			<p class="text-muted-foreground text-xs">{t('Stopping works at once. What somebody has already seen or copied cannot be taken back.')}</p>
		{/if}

		{#if org}
			<form class="grid gap-4" onsubmit={share}>
				{#if orgs.length > 1}
					<Field.Field>
						<Field.Label for="{uid}-org">{t('Organization')}</Field.Label>
						<Select.Root type="single" items={orgs} bind:value={() => orgKey ?? '', (v) => (chosen = v)}>
							<Select.Trigger id="{uid}-org" class="w-full"><Select.Value /></Select.Trigger>
							<Select.Content>
								{#each orgs as o (o.value)}<Select.Item {...o} />{/each}
							</Select.Content>
						</Select.Root>
						<Field.Description>{t('{name} belongs to this organization after you share it.', { name: project.name })}</Field.Description>
					</Field.Field>
				{:else if organizations.memberships.length > 1}
					{const [before, after] = $derived(
						t('{name} belongs to {organization}. To share it with another organization, move it there first, with {menu} in its menu.', { name: project.name, organization: org.name }).split('{menu}')
					)}
					<p class="text-muted-foreground text-sm wrap-anywhere">
						{before}<strong class="font-medium">{t('Organization')}</strong>{after}
					</p>
				{/if}
				<div class="grid gap-4 sm:grid-cols-[1fr_8rem]">
					<Field.Field>
						<Field.Label for="{uid}-person">{t('Person or group')}</Field.Label>
						<Select.Root type="single" items={people} bind:value={() => person, (v) => ((person = v), (typed = ''))} disabled={!people.length}>
							<Select.Trigger id="{uid}-person" class="w-full min-w-0">
								<Select.Value placeholder={unknown ? t('The members are not known') : !members ? t('Loading…') : people.length ? t('Choose a person or a group') : t('Nobody else is in {organization} yet', { organization: org.name })} />
							</Select.Trigger>
							<Select.Content>
								{#each people as p (p.value)}<Select.Item {...p} />{/each}
							</Select.Content>
						</Select.Root>
					</Field.Field>
					<Field.Field>
						<Field.Label for="{uid}-days">{t('For|duration')}</Field.Label>
						<Select.Root type="single" items={durations} bind:value={() => String(chosenDays), (v) => (days = v)}>
							<Select.Trigger id="{uid}-days" class="w-full"><Select.Value /></Select.Trigger>
							<Select.Content>
								{#each durations as d (d.value)}<Select.Item {...d} />{/each}
							</Select.Content>
						</Select.Root>
					</Field.Field>
				</div>
				<Field.Set>
					<Field.Legend variant="label">{t('What they can do')}</Field.Legend>
					<RadioGroup.Root bind:value={() => chosenRole, chooseRole}>
						{#each roles as r (r)}
							<Field.Field orientation="horizontal">
								<RadioGroup.Item value={r} id="{uid}-{r}" aria-describedby="{uid}-{r}-help" />
								<Field.Content>
									<Field.Label for="{uid}-{r}">{t(projectRoleLabel[r])}</Field.Label>
									<Field.Description id="{uid}-{r}-help">{t(projectRoleText[r])}</Field.Description>
								</Field.Content>
							</Field.Field>
						{/each}
					</RadioGroup.Root>
				</Field.Set>
				{#if rules}<p class="text-muted-foreground text-sm wrap-anywhere">{t('Policy of {name}: {rules}.', { name: org.name, rules })}</p>{/if}
				{#if chosenRole === 'full' && member}
					{const [before, after] = $derived(t('Type {name} to give full access').split('{name}'))}
					<div class="border-destructive/60 grid gap-2 rounded-lg border px-3 py-2 text-sm">
						<p>
							{t('{name} will be able to run any command on this computer as you: read and delete your files, use your keys and logins, and install programs. You let in each of their computers after you have compared a code.', { name: member.name })}
						</p>
						<Field.Field>
							<Field.Label for="{uid}-typed"><span>{before}<strong class="font-semibold">{member.name}</strong>{after}</span></Field.Label>
							<Input id="{uid}-typed" bind:value={typed} autocomplete="off" spellcheck="false" />
						</Field.Field>
					</div>
				{/if}
				<div class="bg-muted/50 grid gap-1 rounded-lg border px-3 py-2 text-sm">
					{#if group}<p>{t('This also counts for everybody who is added to {name} later. Whoever is taken out loses it.', { name: group.name })}</p>{/if}
					<p>{t('They see everything that is on the screen of its terminals from now on, also passwords and keys that a program prints, and also in terminals and shells that you open later.')}</p>
					{#if loose.length}
						<p>{t('These act without asking you each time:')}</p>
						<ul class="text-muted-foreground list-disc pl-5">
							{#each loose as m (m.terminal)}<li class="wrap-anywhere">{m.terminal}: {modeLabel(m)}</li>{/each}
						</ul>
					{/if}
				</div>
				{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
				<Dialog.Footer>
					<Button variant="outline" onclick={onclose}>{t('Close')}</Button>
					<Button type="submit" disabled={busy || !ready}>{t('Share')}</Button>
				</Dialog.Footer>
			</form>
		{:else}
			{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
			<p class="rounded-lg border px-3 py-2 text-sm">{t('You are not in an organization yet. Join one, or sign in to a server, in Settings > Organizations.')}</p>
			<Dialog.Footer><Button variant="outline" onclick={onclose}>{t('Close')}</Button></Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
