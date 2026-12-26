<script lang="ts">
	import { nameParts } from '#lib/domain/names.ts';
	import { cn } from '#lib/utils.js';

	/** A name of a file or folder, or a path, with its hidden characters marked. */
	let { name, class: className }: { name: string; class?: string } = $props();

	const parts = $derived(nameParts(name));
</script>

<!-- Isolated and from left to right, so that a name in a right-to-left script cannot reorder what is around it. -->
<!-- prettier-ignore -->
<span dir="ltr" class={cn('isolate whitespace-pre [unicode-bidi:isolate]', className)}>{#each parts as part, i (i)}{#if part.mark}<span
	class="mx-px rounded-sm bg-amber-500/20 px-0.5 font-mono text-[0.85em] text-amber-700 dark:text-amber-300">{part.text}</span
>{:else}{part.text}{/if}{/each}</span>
