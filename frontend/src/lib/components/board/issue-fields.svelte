<script lang="ts" module>
	import type { Parts } from '#lib/state/board.svelte.ts';

	/** What can be chosen for an issue, besides its text. */
	export type Values = Required<Omit<Parts, 'assigneeName' | 'labels'>> & { column: string; labels: string[]; assigneeName?: string };
</script>

<script lang="ts">
	import Choice from '#lib/components/board/choice.svelte';
	import DueDate from '#lib/components/board/due-date.svelte';
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import IssuePriority from '#lib/components/board/issue-priority.svelte';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { kindLabel, LABEL_COLORS, MAX_ISSUE_LABELS, memberName, overdue, POINTS, priorityLabel, type Kind, type Priority } from '#lib/domain/board.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		values: Values;
		disabled?: boolean;
		/** A new issue can still become an epic. Later, it stays one or not. */
		fresh?: boolean;
		done?: boolean;
		onchange: <K extends Exclude<keyof Values, 'labels' | 'assigneeName'>>(part: K, value: string) => void;
		onlabel: (add: string[], remove: string[]) => void;
		oncreate?: (name: string) => void;
	}

	let { values, disabled = false, fresh = false, done = false, onchange, onlabel, oncreate }: Props = $props();

	const uid = $props.id();
	const epic = $derived(values.kind === 'epic');
	const kinds = $derived((Object.keys(kindLabel) as Kind[]).filter((k) => fresh || (k === 'epic') === epic).map((value) => ({ value, label: t(kindLabel[value]) })));
	const priorities = $derived((Object.keys(priorityLabel) as Priority[]).map((value) => ({ value, label: t(priorityLabel[value]) })));
	const columns = $derived(boards.columns.map((c) => ({ value: c.id, label: c.name })));
	const points = $derived([{ value: '-', label: t('None') }, ...POINTS.map((p) => ({ value: String(p), label: String(p) }))]);
	const people = $derived([
		{ value: '', label: t('Unassigned') },
		...boards.members.filter((m) => !m.left || m.id === values.assignee).map((m) => ({ value: m.id, label: memberName(m), person: true }))
	]);
	// The members are not known without the server.
	const assignees = $derived(values.assignee && !people.some((p) => p.value === values.assignee) ? [...people, { value: values.assignee, label: values.assigneeName || t('Somebody'), person: true }] : people);
	const epics = $derived([{ value: '', label: t('No epic') }, ...boards.epics.map((e) => ({ value: e.id, label: e.title, kind: 'epic' }))]);
	const labels = $derived(boards.labels.map((l) => ({ value: l.id, label: l.name, color: LABEL_COLORS[l.color] })));
</script>

{#snippet select(part: 'kind' | 'column' | 'priority' | 'points', label: string, items: { value: string; label: string }[], value: string)}
	<Field.Field class="gap-1">
		<Field.Label for="{uid}-{part}" class="text-muted-foreground text-xs">{label}</Field.Label>
		<Select.Root type="single" {items} {disabled} bind:value={() => value, (v) => v && v !== value && onchange(part, v === '-' ? '' : v)}>
			<Select.Trigger id="{uid}-{part}" size="sm" class="h-8! w-full">
				<span class="flex min-w-0 items-center gap-1.5">{#if part === 'kind'}<IssueKind kind={value} />{:else if part === 'priority'}<IssuePriority priority={value} />{/if}<span class="truncate">{items.find((i) => i.value === value)?.label ?? value}</span></span>
			</Select.Trigger>
			<Select.Content>
				{#each items as i (i.value)}<Select.Item {...i} />{/each}
			</Select.Content>
		</Select.Root>
	</Field.Field>
{/snippet}

<div class="grid grid-cols-2 gap-3">
	{@render select('kind', t('Type'), kinds, values.kind)}
	{#if !epic}{@render select('column', t('Column'), columns, values.column)}{/if}
	<Field.Field class="gap-1">
		<Field.Label for="{uid}-assignee" class="text-muted-foreground text-xs">{t('Assignee')}</Field.Label>
		<Choice id="{uid}-assignee" label={t('Assignee')} options={assignees} value={[values.assignee]} {disabled} onselect={(v) => onchange('assignee', v)} />
	</Field.Field>
	{@render select('priority', t('Priority'), priorities, values.priority)}
	{#if !epic}
		{@render select('points', t('Points'), points, values.points === null ? '-' : String(values.points))}
		<Field.Field class="gap-1">
			<Field.Label for="{uid}-epic" class="text-muted-foreground text-xs">{t('Epic')}</Field.Label>
			<Choice id="{uid}-epic" label={t('Epic')} options={epics} value={[values.epic]} {disabled} onselect={(v) => onchange('epic', v)} />
		</Field.Field>
	{/if}
	<Field.Field class="gap-1">
		<Field.Label for="{uid}-due" class="text-muted-foreground text-xs">{t('Due date')}</Field.Label>
		<DueDate id="{uid}-due" value={values.due} {disabled} late={!done && overdue(values.due)} onselect={(v) => onchange('due', v)} />
	</Field.Field>
	<Field.Field class="col-span-2 gap-1">
		<Field.Label for="{uid}-labels" class="text-muted-foreground text-xs">{t('Labels')}</Field.Label>
		<Choice
			id="{uid}-labels"
			label={t('Labels')}
			options={labels}
			value={values.labels}
			multiple
			none={t('None')}
			{disabled}
			{oncreate}
			onselect={(v) => {
				if (values.labels.includes(v)) onlabel([], [v]);
				else if (values.labels.length < MAX_ISSUE_LABELS) onlabel([v], []);
			}}
		/>
	</Field.Field>
</div>
