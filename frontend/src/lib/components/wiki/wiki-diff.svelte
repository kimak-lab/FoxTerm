<script lang="ts">
	import { codePoint, HIDDEN_CHARS } from '#lib/domain/viewer.ts';
	import { diffOf } from '#lib/domain/wiki.ts';
	import { cn } from '#lib/utils.js';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let { before, after, label }: { before: string; after: string; label: string } = $props();

	const rows = $derived(diffOf(before, after));
	const visible = (s: string) => s.replace(HIDDEN_CHARS, (c) => `[${codePoint(c.codePointAt(0)!)}]`);
</script>

{#if rows.length}
	<div class="overflow-hidden rounded-md border font-mono text-xs select-text" role="group" aria-label={label}>
		{#each rows as row, n (n)}
			{#if row.kind === 'gap'}
				<div class="text-muted-foreground bg-muted/50 px-2 py-1 font-sans">{tn(row.count, '{count} line that is the same', '{count} lines that are the same')}</div>
			{:else}
				<div class={cn('flex gap-2 px-2', row.kind === 'added' && 'bg-emerald-500/15', row.kind === 'removed' && 'bg-red-500/15')}>
					<span class="w-3 shrink-0 select-none" aria-hidden="true">{row.kind === 'added' ? '+' : row.kind === 'removed' ? '−' : ''}</span>
					{#if row.kind !== 'same'}<span class="sr-only">{row.kind === 'added' ? t('Added:') : t('Removed:')}</span>{/if}
					<span class="min-w-0 flex-1 whitespace-pre-wrap wrap-anywhere">{visible(row.text) || ' '}</span>
				</div>
			{/if}
		{/each}
	</div>
{:else}
	<p class="text-muted-foreground text-sm">{t('The text is the same.')}</p>
{/if}
