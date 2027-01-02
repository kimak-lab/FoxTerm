<script lang="ts">
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import IssuePriority from '#lib/components/board/issue-priority.svelte';
	import MemberAvatar from '#lib/components/board/member-avatar.svelte';
	import DragSource from '#lib/components/common/drag-source.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { issueKey, memberName } from '#lib/domain/board.ts';
	import type { Card } from '#lib/domain/types.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	let { card, dragged, target }: { card: Card; dragged: boolean; target: boolean } = $props();

	const key = $derived(issueKey(boards.board, card));
	const epic = $derived(boards.epics.find((e) => e.id === card.epic));
	const person = $derived(boards.members.find((m) => m.id === card.assignee) ?? { name: card.assigneeName });
</script>

<DragSource id={card.id}>
	{#snippet children({ attach, attachHandle })}
		<Table.Row
			{@attach attach}
			{@attach attachHandle}
			data-card={card.id}
			data-state={boards.picked.has(card.id) || detail.id === card.id ? 'selected' : undefined}
			class={cn('cursor-pointer', target && 'border-t-primary border-t-2', dragged && 'opacity-50')}
			onclick={() => void detail.show(card.id)}
		>
			<Table.Cell class="w-8 py-1" onclick={(e: MouseEvent) => e.stopPropagation()}>
				<Checkbox checked={boards.picked.has(card.id)} disabled={!boards.writable} aria-label={t('Select {key}', { key })} onCheckedChange={(on) => (on ? boards.picked.add(card.id) : boards.picked.delete(card.id))} />
			</Table.Cell>
			<Table.Cell class="text-muted-foreground w-28 py-1 text-xs tabular-nums"><span class="flex items-center gap-1.5"><IssueKind kind={card.kind} />{key}</span></Table.Cell>
			<Table.Cell class="py-1">
				<!-- The keyboard opens the issue, and its menu, from here. -->
				<Button
					variant="link"
					size="sm"
					class="text-foreground h-auto max-w-full justify-start p-0 font-normal"
					aria-haspopup="menu"
					onclick={(e: MouseEvent) => {
						e.stopPropagation();
						void detail.show(card.id);
					}}><span class="truncate">{card.title}</span></Button
				>
			</Table.Cell>
			<Table.Cell class="w-36 py-1 text-right">{#if epic}<Badge variant="outline" class="max-w-full"><span class="truncate">{epic.title}</span></Badge>{/if}</Table.Cell>
			<Table.Cell class="w-8 py-1"><IssuePriority priority={card.priority} /></Table.Cell>
			<Table.Cell class="w-12 py-1 text-right">{#if card.points !== null}<Badge variant="secondary" class="tabular-nums">{card.points}</Badge>{/if}</Table.Cell>
			<Table.Cell class="relative w-10 py-1">{#if card.assignee}<MemberAvatar id={card.assignee} name={memberName(person)} /><span class="sr-only">{memberName(person)}</span>{/if}</Table.Cell>
		</Table.Row>
	{/snippet}
</DragSource>
