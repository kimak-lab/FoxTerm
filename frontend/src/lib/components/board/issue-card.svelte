<script lang="ts">
	import DraftIcon from '@lucide/svelte/icons/pencil';
	import ImageIcon from '@lucide/svelte/icons/image';
	import CommentIcon from '@lucide/svelte/icons/message-square';
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import IssuePriority from '#lib/components/board/issue-priority.svelte';
	import MemberAvatar from '#lib/components/board/member-avatar.svelte';
	import DragSource from '#lib/components/common/drag-source.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import * as Card from '#lib/components/ui/card/index.js';
	import { dayTime, issueKey, LABEL_COLORS, memberName, overdue } from '#lib/domain/board.ts';
	import type { Card as Issue } from '#lib/domain/types.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDate, t, tn } from '#lib/domain/i18n/index.ts';

	let { card, dragged, target }: { card: Issue; dragged: boolean; target: boolean } = $props();

	const DAY: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short' };

	const labels = $derived(boards.labels.filter((l) => card.labels?.includes(l.id)));
	const epic = $derived(boards.epics.find((e) => e.id === card.epic));
	const person = $derived(boards.members.find((m) => m.id === card.assignee) ?? { name: card.assigneeName });
</script>

<DragSource id={card.id}>
	{#snippet children({ attach, attachHandle })}
		<li data-card={card.id} class="relative" {@attach attach}>
			{#if target}<div class="bg-primary pointer-events-none absolute inset-x-0 -top-[5px] h-0.5 rounded-full"></div>{/if}
			<Card.Root
				{@attach attachHandle}
				size="sm"
				role="button"
				tabindex={0}
				aria-haspopup="menu"
				aria-current={detail.id === card.id}
				class={cn('hover:bg-muted/40 focus-visible:ring-ring cursor-pointer gap-2 rounded-lg text-left outline-hidden focus-visible:ring-2', detail.id === card.id && 'ring-primary ring-2', dragged && 'opacity-50')}
				onclick={() => void detail.show(card.id)}
			>
				<Card.Header>
					<Card.Title class="line-clamp-3 text-sm font-normal wrap-anywhere">{card.title}</Card.Title>
				</Card.Header>
				<Card.Content class="grid grid-cols-1 gap-2">
					{#if epic || labels.length}
						<div class="flex flex-wrap gap-1">
							{#if epic}<Badge variant="outline" class="max-w-full"><IssueKind kind="epic" /><span class="truncate">{epic.title}</span></Badge>{/if}
							{#each labels as l (l.id)}<Badge variant="secondary" class="max-w-full"><span class={cn('size-2 shrink-0 rounded-full', LABEL_COLORS[l.color])}></span><span class="truncate">{l.name}</span></Badge>{/each}
						</div>
					{/if}
					<div class="text-muted-foreground flex min-h-5 flex-wrap items-center gap-x-1.5 gap-y-1 text-xs">
						<IssueKind kind={card.kind} />
						<span class={cn('whitespace-nowrap tabular-nums', card.done && 'line-through')}>{issueKey(boards.board, card)}</span>
						{#if card.priority !== 'medium'}<IssuePriority priority={card.priority} />{/if}
						{#if card.due}<span class={cn('truncate', !card.done && overdue(card.due) && 'text-destructive font-medium')} title={t('Due date')}>{formatDate(dayTime(card.due), DAY)}</span>{/if}
						{#if card.draft}<span title={t('Unsaved draft')}><DraftIcon class="size-3.5" aria-hidden="true" /><span class="sr-only">{t('Unsaved draft')}</span></span>{/if}
						{#if card.images}<span title={tn(card.images, '{count} image', '{count} images')}><ImageIcon class="size-3.5" aria-hidden="true" /><span class="sr-only">{tn(card.images, '{count} image', '{count} images')}</span></span>{/if}
						{#if card.comments}
							<span class="flex items-center gap-0.5" title={tn(card.comments, '{count} comment', '{count} comments')}>
								<CommentIcon class="size-3.5" aria-hidden="true" /><span aria-hidden="true">{card.comments}</span><span class="sr-only">{tn(card.comments, '{count} comment', '{count} comments')}</span>
							</span>
						{/if}
						<span class="ml-auto flex items-center gap-1.5">
							{#if card.points !== null}<Badge variant="secondary" class="tabular-nums" title={t('Points')}>{card.points}</Badge>{/if}
							{#if card.assignee}<MemberAvatar id={card.assignee} name={memberName(person)} /><span class="sr-only">{memberName(person)}</span>{/if}
						</span>
					</div>
				</Card.Content>
			</Card.Root>
		</li>
	{/snippet}
</DragSource>
