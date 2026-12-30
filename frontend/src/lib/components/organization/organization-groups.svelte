<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { Group, OrganizationDetails } from '#lib/domain/types.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { mayManage } from '#lib/domain/organizations.ts';
	import type { Question } from '#lib/domain/question.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		account: string;
		details: OrganizationDetails;
		onchange: () => Promise<unknown>;
	}

	let { account, details, onchange }: Props = $props();

	const uid = $props.id();
	const groups = $derived(details.groups ?? []);
	const manages = $derived(mayManage(details.role));
	const people = $derived(details.list ?? []);

	/** What the dialog is about. A new group has no ID yet. */
	let editing = $state.raw<Pick<Group, 'id' | 'name'>>();
	let name = $state('');
	let chosen = $state.raw<string[]>([]);
	let error = $state('');
	let busy = $state(false);
	let question = $state.raw<Question>();

	const namesOf = (g: Group) => people.filter((m) => g.members?.includes(m.id)).map((m) => m.name).join(', ') || t('Nobody yet');

	function edit(g?: Group) {
		editing = g ?? { id: '', name: '' };
		name = g?.name ?? '';
		chosen = g?.members ?? [];
		error = '';
	}

	const toggle = (id: string, on: boolean) => (chosen = on ? [...chosen, id] : chosen.filter((c) => c !== id));

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (!editing) return;
		busy = true;
		error = '';
		try {
			await OrganizationsService.SaveGroup(account, details.id, editing.id, { name: name.trim(), members: chosen });
			editing = undefined;
			await onchange();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	function askDelete(g: Group) {
		question = {
			title: t('Delete the group {name}?', { name: g.name }),
			description: t('What was shared with the group is not shared with its members anymore. What was shared with them by name stays.'),
			action: t('Delete group'),
			run: async () => {
				await OrganizationsService.DeleteGroup(account, details.id, g.id);
				await onchange();
			}
		};
	}
</script>

<section class="grid gap-3" aria-label={t('Groups of {name}', { name: details.name })}>
	<div class="flex flex-wrap items-center gap-3">
		<p class="text-muted-foreground min-w-0 flex-1 basis-48">{t('With a group, a project is shared with a whole team at once.')}</p>
		{#if manages}<Button size="sm" onclick={() => edit()}>{t('New group…')}</Button>{/if}
	</div>
	{#if groups.length}
		<ul class="divide-y rounded-lg border">
			{#each groups as g (g.id)}
				<li class="flex flex-wrap items-center gap-2 px-3 py-2">
					<div class="min-w-0 flex-1 basis-48">
						<p class="truncate font-medium">{g.name}{#if g.directory}<Badge variant="secondary" class="ml-2">{t('From the directory')}</Badge>{/if}</p>
						<p class="text-muted-foreground wrap-anywhere">{namesOf(g)}</p>
					</div>
					{#if manages && !g.directory}
						<Button variant="outline" size="sm" aria-label={t('Edit the group {name}', { name: g.name })} onclick={() => edit(g)}>{t('Edit…')}</Button>
						<Button variant="outline" size="sm" aria-label={t('Delete the group {name}', { name: g.name })} onclick={() => askDelete(g)}>{t('Delete…')}</Button>
					{/if}
				</li>
			{/each}
		</ul>
	{:else}
		<p class="text-muted-foreground rounded-lg border border-dashed px-3 py-3">{t('No groups yet.')}{manages ? '' : ` ${t('An Owner or Admin can make one.')}`}</p>
	{/if}
</section>

{#if editing}
	<Dialog.Root open onOpenChange={(open) => !open && (editing = undefined)}>
		<Dialog.Content class="max-h-[85vh] overflow-y-auto sm:max-w-md">
			<form class="grid gap-4" onsubmit={save}>
				<Dialog.Header>
					<Dialog.Title class="pr-8 wrap-anywhere">{editing.id ? t('Group {name}', { name: editing.name }) : t('New group')}</Dialog.Title>
					<Dialog.Description>
						{t('Whoever is added gets what is shared with the group, and whoever is taken out loses it. Both work within a few seconds.')}
					</Dialog.Description>
				</Dialog.Header>
				<Field.Field>
					<Field.Label for="{uid}-name">{t('Name')}</Field.Label>
					<Input id="{uid}-name" bind:value={name} required maxlength={100} autocomplete="off" spellcheck="false" placeholder="Backend" />
				</Field.Field>
				<Field.Set>
					<Field.Legend variant="label">{t('Members')}</Field.Legend>
					{#each people as m (m.id)}
						<Field.Field orientation="horizontal">
							<Checkbox id="{uid}-{m.id}" bind:checked={() => chosen.includes(m.id), (on) => toggle(m.id, on)} />
							<Field.Label for="{uid}-{m.id}" class="min-w-0 font-normal wrap-anywhere">{m.email ? `${m.name} (${m.email})` : m.name}</Field.Label>
						</Field.Field>
					{/each}
				</Field.Set>
				{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
				<Dialog.Footer>
					<Button variant="outline" onclick={() => (editing = undefined)}>{t('Cancel')}</Button>
					<Button type="submit" disabled={busy || !name.trim()}>{t('Save')}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
