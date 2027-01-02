<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { image }: { image: { id: string; name: string } } = $props();

	/** One of a draft is not on the server yet. */
	const sent = $derived(!!detail.open?.images?.some((i) => i.id === image.id));
</script>

<Dialog.Root open onOpenChange={(open) => !open && (detail.zoomed = undefined)}>
	<Dialog.Content class="flex max-h-[95vh] w-fit max-w-[95vw]! flex-col" aria-describedby={undefined}>
		<Dialog.Header><Dialog.Title class="truncate pr-8">{image.name}</Dialog.Title></Dialog.Header>
		<div class="min-h-0 overflow-auto">
			{#await detail.image(image.id)}<Spinner aria-label={t('Loading…')} />{:then src}<img {src} alt={image.name} class="max-w-none" />{:catch}<p class="text-sm">{t('{name} unavailable', { name: image.name })}</p>{/await}
		</div>
		{#if boards.manages && sent}
			<Dialog.Footer><Button variant="destructive" size="sm" disabled={!boards.writable} onclick={() => detail.askWipeImage(image.id)}>{t('Delete forever…')}</Button></Dialog.Footer>
		{/if}
	</Dialog.Content>
</Dialog.Root>
