<script lang="ts">
	import Confirm from '#lib/components/common/confirm.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { keyOf, labelOf, outsideOf } from '#lib/domain/focus.ts';
	import type { Question } from '#lib/domain/question.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let { first, onclose }: { first?: string; onclose: () => void } = $props();

	const uid = $props.id();
	const orgs = $derived(organizations.memberships.map((m) => ({ value: keyOf(m), label: labelOf(m, organizations.memberships) })));
	// Another one than where the user comes from. It stays, also after the first project has moved.
	// svelte-ignore state_referenced_locally
	const source = keyOf(first ? organizations.homeOf(first) : organizations.focus);
	let chosen = $state(keyOf(organizations.memberships.find((m) => keyOf(m) !== source)));
	const to = $derived(organizations.memberships.find((m) => keyOf(m) === chosen));
	const toLabel = $derived(orgs.find((o) => o.value === chosen)?.label ?? '');
	const movable = $derived(to ? outsideOf(projects.local, to, (id) => organizations.homeOf(id)) : []);
	// svelte-ignore state_referenced_locally
	let picked = $state.raw<string[]>(first ? [first] : []);
	/** What is chosen and is not there yet. */
	const selected = $derived(movable.filter((p) => picked.includes(p.id)));
	const all = $derived(!!movable.length && selected.length === movable.length);
	let question = $state.raw<Question>();
	let error = $state('');
	let busy = $state(false);

	function pick(id: string, on: boolean) {
		picked = on ? [...picked, id] : picked.filter((p) => p !== id);
	}

	/** Moving a project ends what is shared of it, so the user hears that first. */
	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!to || !selected.length) return;
		const target = to;
		const moving = [...selected];
		const ids = moving.map((p) => p.id);
		const move = async () => {
			await organizations.moveProjects(ids, target);
			onclose();
		};
		busy = true;
		error = '';
		try {
			const losing = (
				await Promise.all(
					moving.map(async (p) => (await organizations.losing(p.id, target)).map((s) => `${p.name}: ${s.group ? t('{name} (group)', { name: s.name }) : s.name}`))
				)
			).flat();
			if (!losing.length) return await move();
			question = {
				title: tn(ids.length, 'Move {count} project to {organization}?', 'Move {count} projects to {organization}?', { organization: toLabel }),
				description: t('What is shared of these projects with another organization ends at once. What people have already seen or copied cannot be taken back.'),
				details: [{ label: t('Shared with'), names: losing.slice(0, 5), count: losing.length }],
				action: t('Move and stop sharing'),
				run: move
			};
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md">
		<form onsubmit={submit} class="grid min-w-0 gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('Move projects')}</Dialog.Title>
				<Dialog.Description>{t('Choose projects of this computer, and the organization that they belong to from now on.')}</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="{uid}-org">{t('Move to')}</Field.Label>
					<Select.Root type="single" items={orgs} bind:value={() => chosen, (v) => (chosen = v)}>
						<Select.Trigger id="{uid}-org" class="w-full min-w-0"><Select.Value /></Select.Trigger>
						<Select.Content>
							{#each orgs as o (o.value)}<Select.Item {...o} />{/each}
						</Select.Content>
					</Select.Root>
				</Field.Field>
				<Field.Set>
					<Field.Legend variant="label">{t('Projects to move')}</Field.Legend>
					{#if movable.length}
						<div class="flex items-center gap-2 px-3">
							<Checkbox id="{uid}-all" bind:checked={() => all, (on) => (picked = on ? movable.map((p) => p.id) : [])} indeterminate={!all && !!selected.length} />
							<Label for="{uid}-all">{t('Select all ({count})', { count: movable.length })}</Label>
						</div>
						<ul class="grid max-h-[35vh] min-w-0 gap-2 overflow-y-auto rounded-md border p-3">
							{#each movable as p (p.id)}
								{const home = $derived(organizations.homeOf(p.id))}
								<li class="flex min-w-0 items-center gap-2">
									<Checkbox id="{uid}-{p.id}" bind:checked={() => picked.includes(p.id), (on) => pick(p.id, on)} />
									<Label for="{uid}-{p.id}" class="min-w-0 flex-1" title={p.path}><span class="truncate">{p.name}</span></Label>
									{#if home}<span class="text-muted-foreground max-w-32 shrink-0 truncate text-xs">{labelOf(home, organizations.memberships)}</span>{/if}
								</li>
							{/each}
						</ul>
					{:else}
						<p class="text-muted-foreground text-sm wrap-anywhere">{t('All projects are in {organization} already.', { organization: toLabel })}</p>
					{/if}
				</Field.Set>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || !selected.length}>{tn(selected.length, 'Move {count} project', 'Move {count} projects')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
