<script lang="ts">
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Item from '#lib/components/ui/item/index.js';
	import { ScrollArea } from '#lib/components/ui/scroll-area/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import { issueKey } from '#lib/domain/board.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { IssueTrashed } from '#lib/domain/types.ts';
	import { BoardService } from '#lib/infra/backend.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	let all = $state.raw<IssueTrashed[]>();
	let error = $state('');
	let busy = $state(false);

	const list = $derived(all?.filter((i) => i.board === boards.board?.id));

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

	async function load() {
		const place = boards.place;
		if (place) all = (await BoardService.Trash(place.account, place.org)) ?? [];
	}

	// Also after somebody else has put something there.
	$effect(() => {
		void boards.view;
		void attempt(load);
	});

	const restore = (i: IssueTrashed) =>
		attempt(async () => {
			const place = boards.place;
			if (!place) return;
			await BoardService.Restore(place.account, place.org, i.id);
			await load();
		});

	function askWipe(i: IssueTrashed) {
		shell.question = {
			title: t('Delete {key} forever?', { key: issueKey(boards.board, i) }),
			description: t('This cannot be undone.'),
			action: t('Delete forever'),
			run: async () => {
				const place = boards.place;
				if (place) await BoardService.Wipe(place.account, place.org, i.id);
				await load();
			}
		};
	}
</script>

<ScrollArea class="h-full">
	<section class="grid gap-3 p-4" aria-label={t('Trash')}>
		{#if error}<Alert.Root variant="destructive"><Alert.Description class="wrap-anywhere">{error}</Alert.Description></Alert.Root>{/if}
		{#if list?.length}
			<p class="text-muted-foreground text-sm">{t('Issues are deleted forever after 30 days.')}</p>
			<Item.Group class="gap-2">
				{#each list as i (i.id)}
					<Item.Root role="listitem" variant="outline" size="sm">
						<Item.Content class="min-w-0">
							<Item.Title class="block max-w-full truncate" title={i.title}>{issueKey(boards.board, i)} {i.title}</Item.Title>
							<Item.Description>{t('Deleted by {name} on {time}', { name: i.by || t('Somebody'), time: formatDateTime(i.deleted as string) })}</Item.Description>
						</Item.Content>
						<Item.Actions>
							<Button variant="outline" size="sm" disabled={busy || !boards.writable} aria-label={t('Restore {title}', { title: i.title })} onclick={() => restore(i)}>{t('Restore')}</Button>
							{#if boards.manages}<Button variant="ghost" size="sm" disabled={busy || !boards.writable} aria-label={t('Delete {key} forever', { key: issueKey(boards.board, i) })} onclick={() => askWipe(i)}>{t('Delete forever…')}</Button>{/if}
						</Item.Actions>
					</Item.Root>
				{/each}
			</Item.Group>
		{:else if list}
			<Empty.Root>
				<Empty.Header>
					<Empty.Media variant="icon"><TrashIcon /></Empty.Media>
					<Empty.Title>{t('Trash is empty')}</Empty.Title>
					<Empty.Description>{t('Deleted issues stay here for 30 days.')}</Empty.Description>
				</Empty.Header>
			</Empty.Root>
		{:else if !error}
			<div class="grid gap-2" role="status" aria-label={t('Loading…')}>{#each [1, 2, 3] as n (n)}<Skeleton class="h-14 w-full" />{/each}</div>
		{/if}
	</section>
</ScrollArea>
