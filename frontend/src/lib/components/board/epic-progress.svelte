<script lang="ts">
	import { Progress } from '#lib/components/ui/progress/index.js';
	import type { Card } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { epic }: { epic: Pick<Card, 'inside' | 'insideDone'> } = $props();

	const text = $derived(t('{done} of {count} done', { done: epic.insideDone, count: epic.inside }));
</script>

<div class="flex min-w-32 items-center gap-2">
	<Progress value={epic.insideDone} max={Math.max(epic.inside, 1)} aria-label={text} />
	<span class="text-muted-foreground shrink-0 text-xs tabular-nums" aria-hidden="true">{text}</span>
</div>
