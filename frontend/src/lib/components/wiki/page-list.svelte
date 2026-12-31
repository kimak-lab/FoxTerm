<script lang="ts">
	import * as Command from '#lib/components/ui/command/index.js';
	import type { WikiListed } from '#lib/domain/types.ts';
	import { above } from '#lib/domain/wiki.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		pages: readonly Pick<WikiListed, 'id' | 'title'>[];
		onselect: (id: string) => void;
		/** What comes before all pages, with the ID "". */
		first?: string;
	}

	let { pages, onselect, first }: Props = $props();

	/** More would only make typing slow. */
	const MOST = 100;
	let query = $state('');
	const found = $derived.by(() => {
		const words = query.toLowerCase().split(/\s+/).filter(Boolean);
		return pages.filter((p) => words.every((w) => p.title.toLowerCase().includes(w))).slice(0, MOST);
	});
</script>

<Command.Root shouldFilter={false} class="rounded-md border">
	<Command.Input bind:value={query} placeholder={t('Search for a title')} aria-label={t('Search for a title')} />
	<Command.List class="mt-1 max-h-64">
		<Command.Empty>{t('Nothing found.')}</Command.Empty>
		{#if first && !query}<Command.Item value="top" onSelect={() => onselect('')}>{first}</Command.Item>{/if}
		{#each found as p (p.id)}
			{const where = $derived(above(wiki.pages, p.id).map((a) => a.title).join(' / '))}
			<Command.Item value={p.id} onSelect={() => onselect(p.id)}>
				<span class="min-w-0">
					<span class="block truncate">{p.title}</span>
					{#if where}<span class="text-muted-foreground block truncate text-xs">{where}</span>{/if}
				</span>
			</Command.Item>
		{/each}
	</Command.List>
</Command.Root>
