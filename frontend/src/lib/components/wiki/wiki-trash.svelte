<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import type { WikiTrashed } from '#lib/domain/types.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { WikiService } from '#lib/infra/backend.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { formatDateTime, t, tn } from '#lib/domain/i18n/index.ts';

	let list = $state.raw<WikiTrashed[]>();
	let error = $state('');
	let busy = $state(false);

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
		const place = wiki.place;
		if (place) list = (await WikiService.Trash(place.account, place.org)) ?? [];
	}

	// Also after somebody else has put something there.
	$effect(() => {
		void wiki.view;
		void attempt(load);
	});

	const restore = (p: WikiTrashed) =>
		attempt(async () => {
			const place = wiki.place;
			if (!place) return;
			await WikiService.Restore(place.account, place.org, p.id);
			await wiki.select(p.id);
		});

	function askWipe(p: WikiTrashed) {
		shell.question = {
			title: t('Delete {title} for good?', { title: p.title }),
			description: `${p.below ? `${tn(p.below, 'The page below it is deleted too.', 'The {count} pages below it are deleted too.')} ` : ''}${t('Its text and its history cannot be brought back.')}`,
			action: t('Delete for good'),
			run: async () => {
				const place = wiki.place;
				if (place) await WikiService.Wipe(place.account, place.org, p.id);
				await load();
			}
		};
	}
</script>

<section class="h-full overflow-y-auto px-6 py-4" aria-label={t('Trash')}>
	<div class="flex items-center gap-2">
		<h3 class="flex-1 text-lg font-medium">{t('Trash')}</h3>
		<Button variant="outline" size="sm" onclick={() => (wiki.showing = 'page')}>{t('Close')}</Button>
	</div>
	<p class="text-muted-foreground mt-1 text-sm">{t('Everybody can restore a page here. After 30 days, it is deleted for good.')}</p>
	{#if error}<p class="text-destructive mt-3 text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	{#if list?.length}
		<ul class="mt-4 divide-y rounded-lg border">
			{#each list as p (p.id)}
				<li class="flex flex-wrap items-center gap-2 px-3 py-2">
					<div class="min-w-0 flex-1">
						<p class="truncate text-sm font-medium" title={p.title}>{p.title}</p>
						<p class="text-muted-foreground truncate text-xs">
							{t('Deleted by {name} on {time}', { name: p.by || t('Somebody'), time: formatDateTime(p.deleted as string) })}{p.below ? ` · ${tn(p.below, '{count} page below it', '{count} pages below it')}` : ''}
						</p>
					</div>
					<Button variant="outline" size="sm" disabled={busy || !wiki.writable} aria-label={t('Restore {title}', { title: p.title })} onclick={() => restore(p)}>{t('Restore')}</Button>
					{#if wiki.manages}<Button variant="outline" size="sm" disabled={busy || !wiki.writable} aria-label={t('Delete {title} for good', { title: p.title })} onclick={() => askWipe(p)}>{t('Delete for good…')}</Button>{/if}
				</li>
			{/each}
		</ul>
	{:else if list}
		<p class="mt-4 text-sm">{t('The trash is empty.')}</p>
	{/if}
</section>
