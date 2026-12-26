<script lang="ts">
	import { follow } from '#lib/state/follow.svelte.ts';
</script>

<!-- A frame around the whole window while it follows someone. It takes no room, so no terminal changes size. -->
{#if follow.active}<div class="pointer-events-none fixed inset-0 z-50 border-3 border-blue-500" aria-hidden="true"></div>{/if}
<!-- Over the page, because a row that comes and goes would resize the terminals. Screen readers are told above. -->
{#if follow.notice}
	<p class="bg-popover pointer-events-none fixed top-12 left-1/2 z-50 w-max max-w-[90%] -translate-x-1/2 rounded-md border px-3 py-1.5 text-xs shadow-md" aria-hidden="true">
		{follow.notice}
	</p>
{/if}
