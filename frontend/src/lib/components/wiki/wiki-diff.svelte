<script lang="ts">
	import DiffView from '#lib/components/common/diff-view.svelte';
	import { diffOf } from '#lib/domain/wiki.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { before, after, label }: { before: string; after: string; label: string } = $props();

	const rows = $derived(diffOf(before, after));
</script>

{#if rows.length}
	<DiffView {rows} {label} />
{:else}
	<p class="text-muted-foreground text-sm">{t('The text is the same.')}</p>
{/if}
