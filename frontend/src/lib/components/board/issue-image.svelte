<script lang="ts">
	import FailedIcon from '@lucide/svelte/icons/image-off';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** An image in a text. The app has made it anew, so it only is what it looks like. */
	let { id, name }: { id: string; name: string } = $props();

	let attempts = $state(0);

	const label = $derived(name || t('Image'));
</script>

{#key attempts}
	{#await detail.image(id)}
		<Button variant="outline" size="sm" disabled><Spinner aria-label={t('Loading…')} /> {label}</Button>
	{:then src}
		<Button variant="ghost" class="h-auto max-w-full border p-0" aria-label={t('Open {name}', { name: label })} title={label} onclick={() => (detail.zoomed = { id, name: label })}><img {src} alt={label} class="max-h-80 max-w-full rounded-[inherit] object-contain" /></Button>
	{:catch}
		<Button variant="outline" size="sm" title={t('Try again')} onclick={() => attempts++}><FailedIcon /> {t('{name} unavailable', { name: label })}</Button>
	{/await}
{/key}
