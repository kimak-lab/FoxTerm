<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import type { WikiPreview } from '#lib/domain/types.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { WikiService } from '#lib/infra/backend.ts';
	import { on } from '#lib/infra/events.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { t, tn, type Key } from '#lib/domain/i18n/index.ts';

	let { parent, onclose }: { parent: string; onclose: () => void } = $props();

	const reasons: Record<string, Key> = {
		large: 'larger than 256 KB',
		text: 'not text in UTF-8',
		deep: 'too many folders deep',
		name: 'its name cannot be a title, or is there twice',
		link: 'a link to somewhere else',
		many: 'too many pages'
	};

	let preview = $state.raw<WikiPreview>();
	let done = $state(0);
	let error = $state('');
	let busy = $state(false);
	let finished = $state(false);

	const place = wiki.place;
	const under = $derived(wiki.pages.find((p) => p.id === parent)?.title);

	$effect(() =>
		on('wiki-import', ({ data }) => {
			if (data.id === preview?.id) done = data.done;
		})
	);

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

	const choose = () =>
		attempt(async () => {
			if (!place) return;
			const next = await WikiService.ChooseImport(place.account, place.org, parent);
			if (!next.id) return;
			preview = next;
			done = 0;
		});

	const add = () =>
		attempt(async () => {
			await WikiService.Import(preview!.id);
			finished = true;
			await wiki.load();
		});
</script>

<Dialog.Root open onOpenChange={(open) => !open && !busy && onclose()}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>{t('Import Markdown files')}</Dialog.Title>
			<Dialog.Description class="wrap-anywhere">
				{t('Each .md file of a folder becomes a page, and its folders become pages above them. Links between the files keep working. Pages that are there already stay as they are.')}
				{under ? t('The new pages come below {title}.', { title: under }) : t('The new pages come at the top of the wiki.')}
			</Dialog.Description>
		</Dialog.Header>
		{#if preview}
			<div class="grid gap-3 text-sm">
				{#if finished}
					<p role="status">{tn(preview.pages, '{count} page was added.', '{count} pages were added.')}</p>
				{:else if !preview.pages}
					<p>{t('There are no Markdown files in this folder.')}</p>
				{:else}
					<p>
						{tn(preview.pages, '{count} page will be added.', '{count} pages will be added.')}
						{#if preview.others}{tn(preview.others, '{count} other file is left out, such as a picture.', '{count} other files are left out, such as pictures.')}{/if}
					</p>
					<p class="text-muted-foreground wrap-anywhere">{(preview.titles ?? []).slice(0, 12).join(' · ')}{(preview.titles?.length ?? 0) > 12 ? ' · …' : ''}</p>
				{/if}
				{#if preview.skipped?.length}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<div class="bg-muted/50 max-h-48 overflow-y-auto rounded-md border p-3 text-xs" role="region" aria-label={t('Files that are left out')} tabindex="0">
						<h3 class="font-medium">{t('Files that are left out')} ({preview.skipped.length})</h3>
						<ul class="text-muted-foreground">
							{#each preview.skipped.slice(0, 200) as f (f.path)}<li class="wrap-anywhere">{f.path}: {reasons[f.reason] ? t(reasons[f.reason]) : f.reason}</li>{/each}
						</ul>
						{#if preview.skipped.length > 200}<p>{t('and {count} more', { count: preview.skipped.length - 200 })}</p>{/if}
					</div>
				{/if}
				{#if busy && preview.pages}<p role="status">{t('{done} of {count} pages are there.', { done, count: preview.pages })}</p>{/if}
			</div>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}{#if done && !finished}&nbsp;{t('Try again to go on where it stopped.')}{/if}</p>{/if}
		<Dialog.Footer>
			{#if finished}
				<Button onclick={onclose}>{t('Done')}</Button>
			{:else}
				<Button variant="outline" disabled={busy} onclick={onclose}>{t('Cancel')}</Button>
				<Button variant={preview?.pages ? 'outline' : 'default'} disabled={busy} onclick={choose}>{preview ? t('Choose another folder…') : t('Choose a folder…')}</Button>
				{#if preview?.pages}<Button disabled={busy} onclick={add}>{done ? t('Try again') : t('Import')}</Button>{/if}
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
