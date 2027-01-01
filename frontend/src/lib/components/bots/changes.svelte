<script lang="ts">
	import DiffView from '#lib/components/common/diff-view.svelte';
	import WikiDiff from '#lib/components/wiki/wiki-diff.svelte';
	import { changeText, patchRows } from '#lib/domain/bots.ts';
	import type { BotChange } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { changes }: { changes: readonly BotChange[] } = $props();
</script>

<div class="grid min-w-0 gap-3">
	{#each changes as c, n (n)}
		<div class="grid min-w-0 gap-1">
			<p class="text-xs wrap-anywhere select-text"><span class="text-muted-foreground">{changeText(c)}</span> <span class="font-mono">{c.path}{c.to ? ` → ${c.to}` : ''}</span></p>
			{#if c.all}<p class="text-muted-foreground text-xs">{t('Wherever this is in the file:')}</p>{/if}
			{#if c.diff}
				<DiffView rows={patchRows(c.diff)} label={c.path} />
			{:else if c.before || c.after}
				<WikiDiff before={c.before ?? ''} after={c.after ?? ''} label={c.path} />
			{/if}
		</div>
	{/each}
</div>
