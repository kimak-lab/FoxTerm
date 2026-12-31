<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import WikiDiff from '#lib/components/wiki/wiki-diff.svelte';
	import type { WikiRevision } from '#lib/domain/types.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { WikiService } from '#lib/infra/backend.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	/** How many come at once, as on the server. */
	const PAGE = 100;

	let list = $state.raw<WikiRevision[]>();
	let more = $state(false);
	let chosen = $state.raw<WikiRevision>();
	/** The one before it, to show what it has changed. */
	let previous = $state.raw<WikiRevision>();
	let error = $state('');
	let busy = $state(false);

	const page = $derived(wiki.page!.page);
	const { account, org } = wiki.place!;
	// svelte-ignore state_referenced_locally
	const id = page.id;
	const by = (r: WikiRevision) => (r.agent ? t('{name}, through {agent}', { name: r.editor, agent: r.agent }) : r.editor);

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

	const load = (before = 0) =>
		attempt(async () => {
			const next = (await WikiService.Revisions(account, org, id, before)) ?? [];
			list = before ? [...(list ?? []), ...next] : next;
			more = next.length === PAGE;
			if (!before && next[0]) await show(next[0].number);
		});

	async function show(number: number) {
		const [now, last] = await Promise.all([WikiService.Revision(account, org, id, number), number > 1 ? WikiService.Revision(account, org, id, number - 1) : undefined]);
		[chosen, previous] = [now, last];
	}

	$effect(() => void load());

	function askWipe(r: WikiRevision) {
		shell.question = {
			title: t('Delete version {number} for good?', { number: r.number }),
			description: t('Its text cannot be brought back. If there was a password in it, change that password too: backups of the server and other computers can still have it.'),
			action: t('Delete for good'),
			run: async () => {
				await WikiService.WipeRevision(account, org, id, r.number);
				await load();
			}
		};
	}
</script>

<section class="flex h-full min-h-0 flex-col" aria-label={t('History of {title}', { title: page.title })}>
	<div class="flex shrink-0 items-center gap-2 border-b px-4 py-2">
		<h3 class="min-w-0 flex-1 truncate font-medium">{t('History of {title}', { title: page.title })}</h3>
		<Button variant="outline" size="sm" onclick={() => (wiki.showing = 'page')}>{t('Back to the page')}</Button>
	</div>
	{#if error}<p class="text-destructive px-4 py-2 text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	<div class="flex min-h-0 flex-1">
		<ul class="w-56 shrink-0 overflow-y-auto border-r p-1" aria-label={t('Versions')}>
			{#each list ?? [] as r (r.number)}
				<li>
					<button
						type="button"
						class={cn('hover:bg-muted focus-visible:ring-ring w-full rounded-md px-2 py-1.5 text-left text-sm outline-hidden focus-visible:ring-1', chosen?.number === r.number && 'bg-muted')}
						aria-current={chosen?.number === r.number}
						disabled={busy}
						onclick={() => attempt(() => show(r.number))}
					>
						<span class="block truncate">{r.number}. {by(r)}</span>
						<span class="text-muted-foreground block truncate text-xs">{formatDateTime(r.time as string)}{r.gone ? ` · ${t('deleted for good')}` : ''}</span>
					</button>
				</li>
			{/each}
			{#if more}<li class="p-1"><Button variant="outline" size="sm" class="w-full" disabled={busy} onclick={() => load(list!.at(-1)!.number)}>{t('Show older ones')}</Button></li>{/if}
		</ul>
		<div class="min-w-0 flex-1 overflow-y-auto p-4">
			{#if chosen}
				{const newest = $derived(chosen.number === page.revision)}
				<div class="mb-3 flex flex-wrap items-center gap-2">
					<h4 class="min-w-0 flex-1 truncate text-sm font-medium">{chosen.gone ? t('Version {number}', { number: chosen.number }) : chosen.title}</h4>
					{#if !chosen.gone && !newest}
						<Button variant="outline" size="sm" disabled={busy || !wiki.writable || !!wiki.page?.draft} title={wiki.page?.draft ? t('Save or discard your own changes first.') : undefined} onclick={() => wiki.restore(chosen!)}>{t('Restore this version')}</Button>
						{#if wiki.manages}<Button variant="outline" size="sm" disabled={busy || !wiki.writable} onclick={() => askWipe(chosen!)}>{t('Delete for good…')}</Button>{/if}
					{/if}
				</div>
				{#if chosen.gone}
					<p class="text-muted-foreground text-sm">{t('Somebody has deleted the text of this version for good.')}</p>
				{:else}
					{#if previous && !previous.gone && previous.title !== chosen.title}<p class="mb-2 text-sm">{t('The title was {title} before.', { title: previous.title })}</p>{/if}
					<WikiDiff before={previous?.body ?? ''} after={chosen.body ?? ''} label={t('What this version has changed')} />
				{/if}
			{:else if !error}
				<p class="text-muted-foreground text-sm" role="status">{t('Loading…')}</p>
			{/if}
		</div>
	</div>
</section>
