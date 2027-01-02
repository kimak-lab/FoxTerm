<script lang="ts">
	import BoardIcon from '@lucide/svelte/icons/square-kanban';
	import ChevronIcon from '@lucide/svelte/icons/chevrons-up-down';
	import OfflineIcon from '@lucide/svelte/icons/cloud-off';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import type { Snippet } from 'svelte';
	import Backlog from '#lib/components/board/backlog.svelte';
	import BoardColumns from '#lib/components/board/board-columns.svelte';
	import BoardFilters from '#lib/components/board/board-filters.svelte';
	import BoardSettings from '#lib/components/board/board-settings.svelte';
	import BoardTrash from '#lib/components/board/board-trash.svelte';
	import ImageDialog from '#lib/components/board/image-dialog.svelte';
	import IssueDetail from '#lib/components/board/issue-detail.svelte';
	import NewBoard from '#lib/components/board/new-board.svelte';
	import NewIssue from '#lib/components/board/new-issue.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import { Progress } from '#lib/components/ui/progress/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import * as Sheet from '#lib/components/ui/sheet/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDateTime, t, tm, tn } from '#lib/domain/i18n/index.ts';

	$effect(() => boards.connect());
	$effect(() => detail.connect());

	let width = $state(0);
	/** Whether an issue fits next to the board. */
	const wide = $derived(width >= 860);
	const view = $derived(boards.view);
</script>

{#snippet empty(title: string, text: string, buttons?: Snippet)}
	<Empty.Root class="h-full">
		<Empty.Header>
			<Empty.Media variant="icon"><BoardIcon /></Empty.Media>
			<Empty.Title>{title}</Empty.Title>
			{#if text}<Empty.Description>{text}</Empty.Description>{/if}
		</Empty.Header>
		{#if buttons}<Empty.Content>{@render buttons()}</Empty.Content>{/if}
	</Empty.Root>
{/snippet}

{#snippet create()}<Button disabled={!boards.writable} onclick={() => (boards.creating = true)}>{t('New board')}</Button>{/snippet}
{#snippet createIssue()}<Button disabled={!boards.writable} onclick={() => (boards.adding = {})}>{t('New issue')}</Button>{/snippet}
{#snippet clear()}<Button variant="outline" onclick={() => boards.clear()}>{t('Clear filters')}</Button>{/snippet}

{#snippet strip(text: string, buttons?: Snippet, danger = false)}
	<Alert.Root variant={danger ? 'destructive' : 'default'} role={danger ? 'alert' : 'status'} class={cn('flex shrink-0 items-center gap-2 rounded-none border-x-0 border-t-0 px-3 py-1', !danger && 'bg-amber-500/10')}>
		<Alert.Description class="min-w-0 flex-1 text-xs wrap-anywhere">{text}</Alert.Description>
		{@render buttons?.()}
	</Alert.Root>
{/snippet}

{#snippet dismissError()}<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss error')} title={t('Dismiss')} onclick={() => (boards.error = '')}><XIcon /></Button>{/snippet}
{#snippet dismissSaid()}<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss')} title={t('Dismiss')} onclick={() => (boards.said = '')}><XIcon /></Button>{/snippet}
{#snippet olderButtons()}
	<Button variant="outline" size="xs" onclick={() => void boards.export(true)}>{t('Export…')}</Button>
	<Button variant="ghost" size="xs" onclick={() => boards.askDropOlder()}>{t('Discard…')}</Button>
{/snippet}

{#snippet main()}
	{#if boards.tab === 'trash'}
		<BoardTrash />
	{:else if boards.filtered && !boards.cards.length}
		{@render empty(t('No matching issues'), '', clear)}
	{:else if !boards.all.length && !view?.left}
		{@render empty(t('No issues yet'), t('Create the first issue for this board.'), createIssue)}
	{:else if boards.tab === 'backlog'}
		<Backlog />
	{:else}
		<BoardColumns />
	{/if}
{/snippet}

<div class="flex h-full min-h-0 flex-col" bind:clientWidth={width}>
	{#if view?.ready && !view.old}
		{#if view.silent}{@render strip(t('Offline. Showing the copy from {time}.', { time: formatDateTime(view.checked as string) }))}{:else if view.problem}{@render strip(t('Could not update: {problem}', { problem: tm(view.problem) }))}{/if}
		{#if view.older}{@render strip(tn(view.older, 'The server was restored. {count} newer issue is only here.', 'The server was restored. {count} newer issues are only here.'), olderButtons)}{/if}
	{/if}
	{#if boards.problem && view}{@render strip(boards.problem, undefined, true)}{/if}
	{#if boards.error}{@render strip(boards.error, dismissError, true)}{/if}
	{#if boards.exporting}
		<div class="flex items-center gap-3 border-b px-3 py-1.5 text-xs" role="status">{t('Exporting…')}<Progress class="max-w-60" value={boards.exporting.done} max={boards.exporting.all || 1} aria-label={t('Exporting…')} /></div>
	{/if}
	{#if boards.said}{@render strip(boards.said, dismissSaid)}{/if}

	{#if !boards.place}
		{@render empty(t('No organization'), t('Join an organization in the settings first.'))}
	{:else if !view}
		{#if boards.problem}{@render empty(t('Boards are not available'), boards.problem)}{:else}<div class="flex gap-3 p-3" role="status" aria-label={t('Loading…')}>{#each [1, 2, 3] as n (n)}<Skeleton class="h-64 w-72" />{/each}</div>{/if}
	{:else if view.old && !boards.list.length}
		{@render empty(t('This server has no boards'), t('Ask the server operator to update it.'))}
	{:else if !view.ready}
		{@render empty(t('Getting the boards'), view.silent ? t('The server does not answer yet.') : view.problem ? tm(view.problem) : '')}
	{:else if !boards.board}
		{@render empty(t('No boards yet'), boards.manages ? t('Everyone here and the server operator can read boards.') : t('An Owner or Admin can create one.'), boards.manages ? create : undefined)}
	{:else}
		<div class="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2">
			<DropdownMenu.Root>
				<DropdownMenu.Trigger>
					{#snippet child({ props })}<Button {...props} variant="ghost" size="sm" class="max-w-56"><BoardIcon /><span class="truncate">{boards.board?.name}</span><ChevronIcon class="text-muted-foreground" /></Button>{/snippet}
				</DropdownMenu.Trigger>
				<DropdownMenu.Content class="max-w-72 min-w-48">
					<DropdownMenu.RadioGroup value={boards.board.id} onValueChange={(id) => void boards.choose(id)}>
						{#each boards.list as b (b.id)}<DropdownMenu.RadioItem value={b.id} closeOnSelect><span class="truncate">{b.name}</span><DropdownMenu.Shortcut>{b.key}</DropdownMenu.Shortcut></DropdownMenu.RadioItem>{/each}
					</DropdownMenu.RadioGroup>
					<DropdownMenu.Separator />
					{#if boards.manages}
						<DropdownMenu.Item disabled={!boards.writable} onSelect={() => (boards.creating = true)}>{t('New board…')}</DropdownMenu.Item>
						<DropdownMenu.Item disabled={!boards.writable} onSelect={() => (boards.settings = true)}>{t('Board settings…')}</DropdownMenu.Item>
					{/if}
					<DropdownMenu.Item disabled={!!boards.exporting} onSelect={() => void boards.export(false)}>{t('Export…')}</DropdownMenu.Item>
				</DropdownMenu.Content>
			</DropdownMenu.Root>
			<Tabs.Root bind:value={() => boards.tab, (v) => (boards.tab = v as typeof boards.tab)}>
				<Tabs.List aria-label={t('View')}>
					<Tabs.Trigger value="board">{t('Board')}</Tabs.Trigger>
					<Tabs.Trigger value="backlog">{t('Backlog')}</Tabs.Trigger>
					<Tabs.Trigger value="trash" disabled={!boards.writable}>{t('Trash')}</Tabs.Trigger>
				</Tabs.List>
			</Tabs.Root>
			{#if boards.tab !== 'trash'}<BoardFilters />{/if}
			<Button size="sm" class="ml-auto" disabled={!boards.writable} onclick={() => (boards.adding = {})}><PlusIcon /> {t('New issue')}</Button>
		</div>
		<div class="min-h-0 flex-1">
			<Resizable.PaneGroup direction="horizontal" autoSaveId="board">
				<Resizable.Pane id="board" order={0} minSize={30}>{@render main()}</Resizable.Pane>
				{#if detail.id && wide}
					<Resizable.Handle withHandle aria-label={t('Resize the issue')} />
					<Resizable.Pane id="issue" order={1} defaultSize={40} minSize={25} maxSize={70}><IssueDetail /></Resizable.Pane>
				{/if}
			</Resizable.PaneGroup>
		</div>
		{#if detail.id && !wide && width}
			<Sheet.Root open onOpenChange={(open) => !open && detail.close()}>
				<Sheet.Content showCloseButton={false} class="w-full! max-w-xl! gap-0" aria-describedby={undefined} escapeKeydownBehavior={detail.editing || detail.changing ? 'ignore' : 'close'}>
					<Sheet.Title class="sr-only">{t('Issue')}</Sheet.Title>
					<IssueDetail />
				</Sheet.Content>
			</Sheet.Root>
		{/if}
	{/if}
</div>

{#if boards.creating}<NewBoard onclose={() => (boards.creating = false)} />{/if}
{#if boards.settings && boards.board}<BoardSettings onclose={() => (boards.settings = false)} />{/if}
{#if boards.adding && boards.board}<NewIssue from={boards.adding} onclose={() => (boards.adding = undefined)} />{/if}
{#if detail.zoomed}<ImageDialog image={detail.zoomed} />{/if}
