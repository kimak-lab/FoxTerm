<script lang="ts">
	import { openLabel } from '#lib/domain/editors.ts';
	import type { Editor } from '#lib/domain/types.ts';
	import { tm } from '#lib/domain/i18n/index.ts';

	/** computer is the name of the other computer that has the project, if it is not this one. */
	let { editor, computer }: { editor: Editor; computer?: string } = $props();
</script>

<span class="grid">
	{openLabel(editor, computer)}
	{#if computer && editor.remoteNote}<span class="text-muted-foreground text-xs">{tm(editor.remoteNote)}</span>{/if}
</span>
