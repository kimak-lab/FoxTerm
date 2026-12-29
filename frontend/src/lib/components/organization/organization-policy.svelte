<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { OrganizationDetails, Policy } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { mayManage } from '#lib/domain/organizations.ts';
	import { durationLabel, DURATIONS, policyText, projectRoleLabel, projectRoles } from '#lib/domain/sharing.ts';

	interface Props {
		account: string;
		details: OrganizationDetails;
		onchange: () => Promise<unknown>;
	}

	let { account, details, onchange }: Props = $props();

	const uid = $props.id();
	const rules = $derived(policyText(details.policy));
	const roles = [...projectRoles].reverse().map((r) => ({ value: r as string, label: r === 'full' ? 'No limit' : projectRoleLabel[r] }));

	let editing = $state.raw<Policy>();
	let error = $state('');
	let busy = $state(false);

	/** Also a number that this version does not offer. */
	const lengths = $derived(
		[...new Set([...DURATIONS, editing?.maxDays || 0])].sort((a, b) => a - b).map((d) => ({ value: String(d), label: d ? durationLabel(d) : 'No limit' }))
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!editing) return;
		busy = true;
		error = '';
		try {
			await OrganizationsService.SetPolicy(account, details.id, editing);
			editing = undefined;
			await onchange();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

{#if rules || mayManage(details.role)}
	<section class="grid gap-2" aria-label="Policy of {details.name}">
		<div class="flex items-center gap-2">
			<h4 class="flex-1 text-sm font-medium">Policy</h4>
			{#if mayManage(details.role)}
				<Button variant="outline" size="sm" onclick={() => ((editing = { ...details.policy }), (error = ''))}>Change policy…</Button>
			{/if}
		</div>
		<p class="text-muted-foreground text-sm wrap-anywhere">{rules ? `On the computers of all members: ${rules}.` : 'No limits. Everybody decides what they share from their computer.'}</p>
	</section>
{/if}

{#if editing}
	<Dialog.Root open onOpenChange={(open) => !open && (editing = undefined)}>
		<Dialog.Content class="max-h-[85vh] overflow-y-auto sm:max-w-md">
			<form class="grid gap-4" onsubmit={save}>
				<Dialog.Header>
					<Dialog.Title class="pr-8 wrap-anywhere">Policy of {details.name}</Dialog.Title>
					<Dialog.Description>
						It limits what members can share from their computers, also what they share already. It never opens anything on a computer. The FoxTerm of each member applies
						it, so it prevents mistakes, not somebody who changes their FoxTerm on purpose.
					</Dialog.Description>
				</Dialog.Header>
				<Field.Field>
					<Field.Label for="{uid}-role">The most that others can do</Field.Label>
					<Select.Root type="single" items={roles} bind:value={() => editing?.maxRole || 'full', (v) => (editing = { ...editing, maxRole: v === 'full' ? '' : v })}>
						<Select.Trigger id="{uid}-role" class="w-full"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each roles as r (r.value)}<Select.Item {...r} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
				<Field.Field>
					<Field.Label for="{uid}-days">The longest time to share something</Field.Label>
					<Select.Root type="single" items={lengths} bind:value={() => String(editing?.maxDays || 0), (v) => (editing = { ...editing, maxDays: Number(v) })}>
						<Select.Trigger id="{uid}-days" class="w-full"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each lengths as d (d.value)}<Select.Item {...d} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
				<Field.Field orientation="horizontal">
					<Field.Content>
						<Field.Label for="{uid}-agents">Agents ask before they send</Field.Label>
						<Field.Description>In a shared project, an agent then always asks the owner of the computer before it sends a prompt.</Field.Description>
					</Field.Content>
					<Switch id="{uid}-agents" bind:checked={() => !!editing?.confirmAgents, (on) => (editing = { ...editing, confirmAgents: on })} />
				</Field.Field>
				<Field.Field orientation="horizontal">
					<Field.Content>
						<Field.Label for="{uid}-screens">No sharing of screens</Field.Label>
						<Field.Description>Members cannot show each other the screen of their computer. Their own computers are not limited.</Field.Description>
					</Field.Content>
					<Switch id="{uid}-screens" bind:checked={() => !!editing?.noScreens, (on) => (editing = { ...editing, noScreens: on })} />
				</Field.Field>
				{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
				<Dialog.Footer>
					<Button variant="outline" onclick={() => (editing = undefined)}>Cancel</Button>
					<Button type="submit" disabled={busy}>Save</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
{/if}
