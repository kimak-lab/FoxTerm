<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import BacklogSection from '#lib/components/board/backlog-section.svelte';
	import EpicProgress from '#lib/components/board/epic-progress.svelte';
	import IssueDrag from '#lib/components/board/issue-drag.svelte';
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import IssueMenu from '#lib/components/board/issue-menu.svelte';
	import MemberAvatar from '#lib/components/board/member-avatar.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { ButtonGroup } from '#lib/components/ui/button-group/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import * as Table from '#lib/components/ui/table/index.js';
	import { issueKey, memberName } from '#lib/domain/board.ts';
	import { boards, type Part } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	let epicsOpen = $state(true);

	const inColumn = $derived(Map.groupBy(boards.cards.filter((c) => c.kind !== 'epic'), (c) => c.column));
	const columns = $derived(boards.columns.filter((c) => c.kind !== 'done'));
	const epics = $derived(boards.filtered ? boards.cards.filter((c) => c.kind === 'epic') : boards.epics);
	const picked = $derived(boards.all.filter((c) => boards.picked.has(c.id)));

	const change = (part: Part, value: string) => void boards.change(picked, part, value);
</script>

{#snippet menu(label: string, items: { value: string; label: string }[], run: (value: string) => void)}
	<DropdownMenu.Root>
		<DropdownMenu.Trigger>
			{#snippet child({ props })}<Button {...props} variant="outline" size="sm" disabled={!boards.writable}>{label}</Button>{/snippet}
		</DropdownMenu.Trigger>
		<DropdownMenu.Content class="max-h-80 max-w-64 min-w-40 overflow-y-auto">
			{#each items as i (i.value)}<DropdownMenu.Item onSelect={() => run(i.value)}><span class="truncate">{i.label}</span></DropdownMenu.Item>{/each}
		</DropdownMenu.Content>
	</DropdownMenu.Root>
{/snippet}

<div class="flex h-full flex-col">
	{#if picked.length}
		<div class="flex flex-wrap items-center gap-2 border-b px-3 py-2">
			<span class="text-sm" role="status">{t('{count} selected', { count: picked.length })}</span>
			<ButtonGroup aria-label={t('Change selected')}>
				{@render menu(t('Move to'), boards.columns.map((c) => ({ value: c.id, label: c.name })), (to) => void boards.move({ ids: picked.map((c) => c.id), to }))}
				{@render menu(t('Assignee'), [{ value: '', label: t('Unassigned') }, ...boards.members.filter((m) => !m.left).map((m) => ({ value: m.id, label: m.name }))], (v) => change('assignee', v))}
				{@render menu(t('Epic'), [{ value: '', label: t('No epic') }, ...boards.epics.map((e) => ({ value: e.id, label: e.title }))], (v) => change('epic', v))}
				<Button variant="outline" size="sm" disabled={!boards.writable} onclick={() => boards.askDelete(picked)}>{t('Delete…')}</Button>
			</ButtonGroup>
			<Button variant="ghost" size="sm" onclick={() => boards.picked.clear()}>{t('Clear')}</Button>
		</div>
	{/if}
	<IssueMenu class="min-h-0 flex-1">
		<IssueDrag class="h-full">
			{#snippet children(drag)}
				<ScrollArea class="h-full">
					<div class="grid gap-3 p-3">
						{#if !boards.filtered || epics.length}
							<Collapsible.Root bind:open={epicsOpen}>
								<section aria-label={t('Epics')} class="rounded-lg border">
									<div class="bg-muted/50 flex items-center gap-2 rounded-t-lg px-2 py-1">
										<Collapsible.Trigger>
											{#snippet child({ props })}
												<Button {...props} variant="ghost" size="sm"><ChevronIcon class={cn('transition-transform motion-reduce:transition-none', epicsOpen && 'rotate-90')} />{t('Epics')}</Button>
											{/snippet}
										</Collapsible.Trigger>
										<Badge variant="secondary" class="tabular-nums">{epics.length}</Badge>
										<Button variant="ghost" size="icon-xs" class="ml-auto" disabled={!boards.writable} aria-label={t('New epic')} title={t('New epic')} onclick={() => (boards.adding = { column: '' })}><PlusIcon /></Button>
									</div>
									<Collapsible.Content>
										{#if epics.length}
											<Table.Root class="table-fixed" aria-label={t('Epics')}>
												<Table.Body>
													{#each epics as e (e.id)}
														{const person = $derived(boards.members.find((m) => m.id === e.assignee) ?? { name: e.assigneeName })}
														<Table.Row data-card={e.id} data-state={detail.id === e.id ? 'selected' : undefined} class="cursor-pointer" onclick={() => void detail.show(e.id)}>
															<Table.Cell class="text-muted-foreground w-28 py-1 text-xs tabular-nums"><span class="flex items-center gap-1.5"><IssueKind kind="epic" />{issueKey(boards.board, e)}</span></Table.Cell>
															<Table.Cell class="py-1">
																<Button
																	variant="link"
																	size="sm"
																	class="text-foreground h-auto max-w-full justify-start p-0 font-normal"
																	aria-haspopup="menu"
																	onclick={(event: MouseEvent) => {
																		event.stopPropagation();
																		void detail.show(e.id);
																	}}><span class="truncate">{e.title}</span></Button
																>
															</Table.Cell>
															<Table.Cell class="w-44 py-1"><EpicProgress epic={e} /></Table.Cell>
															<Table.Cell class="relative w-10 py-1">{#if e.assignee}<MemberAvatar id={e.assignee} name={memberName(person)} /><span class="sr-only">{memberName(person)}</span>{/if}</Table.Cell>
														</Table.Row>
													{/each}
												</Table.Body>
											</Table.Root>
										{:else}
											<p class="text-muted-foreground px-3 py-2 text-sm">{t('No epics')}</p>
										{/if}
									</Collapsible.Content>
								</section>
							</Collapsible.Root>
						{/if}
						{#each columns as column (column.id)}
							<BacklogSection {column} cards={inColumn.get(column.id) ?? []} {drag} />
						{/each}
					</div>
				</ScrollArea>
			{/snippet}
		</IssueDrag>
	</IssueMenu>
</div>
