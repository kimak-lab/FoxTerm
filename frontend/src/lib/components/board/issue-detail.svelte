<script lang="ts">
	import CopyIcon from '@lucide/svelte/icons/copy';
	import MoreIcon from '@lucide/svelte/icons/ellipsis';
	import EditIcon from '@lucide/svelte/icons/pencil';
	import XIcon from '@lucide/svelte/icons/x';
	import { tick } from 'svelte';
	import EpicProgress from '#lib/components/board/epic-progress.svelte';
	import IssueComments from '#lib/components/board/issue-comments.svelte';
	import IssueEditor from '#lib/components/board/issue-editor.svelte';
	import IssueFields from '#lib/components/board/issue-fields.svelte';
	import IssueHistory from '#lib/components/board/issue-history.svelte';
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import IssueMarkdown from '#lib/components/board/issue-markdown.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Item from '#lib/components/ui/item/index.js';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import * as Tooltip from '#lib/components/ui/tooltip/index.js';
	import { issueKey, nextColor } from '#lib/domain/board.ts';
	import { boards, type Part } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	let tab = $state('comments');
	let close = $state<HTMLElement | null>(null);

	const issue = $derived(detail.issue);
	/** What is still moving is already there. */
	const card = $derived(boards.all.find((c) => c.id === detail.id) ?? boards.cards.find((c) => c.id === detail.id));
	const key = $derived(issue ? issueKey(boards.board, issue) : '');
	const comments = $derived(detail.open?.comments?.filter((c) => !c.gone).length ?? 0);
	const values = $derived({
		kind: issue?.kind ?? '',
		column: card?.column ?? issue?.column ?? '',
		assignee: issue?.assignee ?? '',
		assigneeName: issue?.assigneeName ?? '',
		priority: issue?.priority ?? '',
		points: issue?.points ?? null,
		epic: issue?.epic ?? '',
		due: issue?.due ?? '',
		labels: issue?.labels ?? []
	});

	$effect(() => close?.focus());

	function change(part: Part | 'column', value: string) {
		if (!issue) return;
		if (part === 'column') void boards.move({ ids: [issue.id], to: value });
		else void boards.change([{ ...values, id: issue.id }], part, value);
	}

	async function leave() {
		const { id } = detail;
		detail.close();
		await tick();
		document.querySelector<HTMLElement>(`[data-card="${id}"] :is([role=button], button:not([role=checkbox]))`)?.focus();
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || e.defaultPrevented || detail.editing || detail.changing) return;
		if ((e.target as HTMLElement).closest('textarea, [role=dialog] [role=dialog], [role=menu]')) return;
		e.preventDefault();
		void leave();
	}
</script>

{#snippet action(label: string, Icon: typeof XIcon, run: () => void)}
	<Tooltip.Root>
		<Tooltip.Trigger>{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label={label} onclick={run}><Icon /></Button>{/snippet}</Tooltip.Trigger>
		<Tooltip.Content>{label}</Tooltip.Content>
	</Tooltip.Root>
{/snippet}

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section class="flex h-full min-h-0 flex-col" aria-label={key || t('Issue')} {onkeydown}>
	<div class="flex shrink-0 items-center gap-1 border-b py-1.5 pr-2 pl-4">
		{#if issue}<IssueKind kind={issue.kind ?? ''} />{/if}
		<h3 class="ml-1 text-sm font-medium tabular-nums select-text">{key}</h3>
		{#if issue}{@render action(t('Copy key'), CopyIcon, () => void shell.copy(key))}{/if}
		<span class="flex-1"></span>
		{#if issue && !detail.editing && !detail.missing}
			<Button variant="ghost" size="sm" disabled={!boards.writable} onclick={() => detail.edit()}><EditIcon /> {t('Edit')}</Button>
			<DropdownMenu.Root>
				<DropdownMenu.Trigger>
					{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label={t('More')} title={t('More')}><MoreIcon /></Button>{/snippet}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content align="end" class="min-w-40">
					{#if issue.kind === 'epic'}<DropdownMenu.Item disabled={!boards.writable} onSelect={() => (boards.adding = { epic: issue.id })}>{t('New issue')}</DropdownMenu.Item>{/if}
					<DropdownMenu.Item variant="destructive" disabled={!boards.writable} onSelect={() => boards.askDelete([issue], () => void leave())}>{t('Delete…')}</DropdownMenu.Item>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
		{/if}
		<Button bind:ref={close} variant="ghost" size="icon-sm" aria-label={t('Close issue')} title={t('Close')} onclick={() => void leave()}><XIcon /></Button>
	</div>
	<ScrollArea class="min-h-0 flex-1">
		<div class="grid min-w-0 gap-4 p-4">
			{#if detail.error}<Alert.Root variant="destructive"><Alert.Description class="wrap-anywhere">{detail.error}</Alert.Description></Alert.Root>{/if}
			{#if detail.said}<p class="text-muted-foreground text-xs" role="status">{detail.said}</p>{/if}
			{#if !issue && !detail.missing}
				<div class="grid gap-3" role="status" aria-label={t('Loading…')}><Skeleton class="h-6 w-3/4" /><Skeleton class="h-24 w-full" /></div>
			{/if}
			{#if detail.editing}
				{#key detail.editing.id}<IssueEditor />{/key}
			{:else if issue && !detail.missing}
				{#if detail.unsaved}
					<Alert.Root role="status">
						<Alert.Title>{t('Unsaved draft')}</Alert.Title>
						<Alert.Action>
							<Button variant="outline" size="xs" disabled={!boards.writable} onclick={() => detail.edit()}>{t('Continue')}</Button>
							<Button variant="ghost" size="xs" onclick={() => detail.discard()}>{t('Discard…')}</Button>
						</Alert.Action>
					</Alert.Root>
				{/if}
				<h4 class="text-lg leading-snug font-semibold wrap-anywhere select-text">{issue.title}</h4>
				<IssueFields
					{values}
					disabled={!boards.writable}
					done={!!issue.done}
					onchange={change}
					onlabel={(add, remove) => void boards.label(values.labels ? { id: issue.id, labels: values.labels } : issue, add, remove)}
					oncreate={(name) => void boards.newLabel({ id: issue.id, labels: values.labels }, name, nextColor(boards.labels))}
				/>
				{#if issue.body}
					<IssueMarkdown text={issue.body} />
				{:else}
					<p class="text-muted-foreground text-sm">{t('No description')}</p>
				{/if}
				{#if issue.kind === 'epic'}
					{const inside = $derived(detail.open?.inside ?? [])}
					<section class="grid gap-2" aria-label={t('Issues in this epic')}>
						{#if inside.length}
							<EpicProgress epic={{ inside: inside.length, insideDone: inside.filter((c) => c.done).length }} />
							<Item.Group class="gap-1">
								{#each inside as c (c.id)}
									<div role="listitem"><Item.Root variant="outline" size="xs">
										{#snippet child({ props })}
											<button type="button" {...props} class={cn(props.class as string, 'hover:bg-muted text-left')} onclick={() => void detail.show(c.id)}>
												<Item.Media><IssueKind kind={c.kind} /></Item.Media>
												<Item.Content><Item.Title class={cn('font-normal', c.done && 'text-muted-foreground line-through')}>{issueKey(boards.board, c)} {c.title}</Item.Title></Item.Content>
											</button>
										{/snippet}
									</Item.Root></div>
								{/each}
							</Item.Group>
						{:else}
							<Empty.Root class="p-4"><Empty.Header><Empty.Title class="text-sm">{t('No issues')}</Empty.Title></Empty.Header></Empty.Root>
						{/if}
					</section>
				{/if}
				<Tabs.Root bind:value={tab}>
					<Tabs.List>
						<Tabs.Trigger value="comments">{t('Comments')}{#if comments}<Badge variant="secondary" class="tabular-nums">{comments}</Badge>{/if}</Tabs.Trigger>
						<Tabs.Trigger value="history" disabled={!boards.writable}>{t('History')}</Tabs.Trigger>
					</Tabs.List>
					<Tabs.Content value="comments" class="pt-2"><IssueComments /></Tabs.Content>
					<Tabs.Content value="history" class="pt-2">{#if tab === 'history'}{#key issue.id}<IssueHistory />{/key}{/if}</Tabs.Content>
				</Tabs.Root>
				<p class="text-muted-foreground text-xs">{t('Created by {name} on {time}', { name: issue.creator || t('Somebody'), time: formatDateTime(issue.created as string) })}</p>
			{/if}
		</div>
	</ScrollArea>
</section>
