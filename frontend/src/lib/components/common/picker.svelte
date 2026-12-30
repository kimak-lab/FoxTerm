<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevrons-up-down';
	import { tick, untrack } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Command from '#lib/components/ui/command/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import type { Catalog, Option } from '#lib/state/catalog.svelte.ts';
	import { fontFamily } from '#lib/infra/themes.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		id: string;
		catalog: Catalog;
		/** Empty means the default. */
		value: string;
		onselect: (value: string) => void;
		/** What the default is called. */
		defaultLabel: string;
		searchLabel: string;
	}

	let { id, catalog, value, onselect, defaultLabel, searchLabel }: Props = $props();

	let open = $state(false);
	let trigger = $state<HTMLElement | null>(null);

	const options = $derived.by(() => {
		const all: Option[] = [{ value: '', label: defaultLabel }, ...catalog.options];
		// The saved choice can be missing, for example while the list loads.
		if (!all.some((o) => o.value === value)) all.splice(1, 0, { value, label: value });
		return all;
	});
	const current = $derived(options.find((o) => o.value === value));

	$effect(() => untrack(() => catalog.load()));

	/** Every word has to occur. The built-in search also accepts letters that are far apart. */
	function filter(_: string, search: string, keywords: string[] = []) {
		const text = keywords.join(' ').toLowerCase();
		return search.toLowerCase().split(/\s+/).every((word) => text.includes(word)) ? 1 : 0;
	}

	function select(next: string) {
		open = false;
		if (next !== value) onselect(next);
		void tick().then(() => trigger?.focus());
	}
</script>

<Popover.Root bind:open>
	<Popover.Trigger bind:ref={trigger}>
		{#snippet child({ props })}
			<Button {...props} {id} variant="outline" role="combobox" aria-expanded={open} class="w-full justify-between font-normal">
				<span class={cn('truncate', !value && 'text-muted-foreground')}>{current?.label}</span>
				<ChevronIcon class="text-muted-foreground" />
			</Button>
		{/snippet}
	</Popover.Trigger>
	<Popover.Content class="w-(--bits-popover-anchor-width) min-w-72 p-0" align="start">
		<Command.Root value={value || defaultLabel} {filter}>
			<Command.Input placeholder={searchLabel} aria-label={searchLabel} />
			<Command.List class="mt-1">
				<Command.Empty>{catalog.loading ? t('Loading…') : t('Nothing found.')}</Command.Empty>
				{#each options as o (o.value)}
					<Command.Item
						value={o.value || defaultLabel}
						keywords={[o.label, o.value, o.description ?? '']}
						data-checked={o.value === value}
						onSelect={() => select(o.value)}
					>
						<span class="min-w-0">
							<span class="block truncate" style:font-family={o.font && fontFamily(o.font)}>{o.label}</span>
							{#if o.description}<span class="text-muted-foreground block truncate text-xs">{o.description}</span>{/if}
						</span>
					</Command.Item>
				{/each}
			</Command.List>
			{#if catalog.error}
				<div class="flex items-start gap-2 border-t p-2 text-xs">
					<p class="text-destructive min-w-0 flex-1 wrap-anywhere" role="alert">{catalog.error}</p>
					<Button variant="outline" size="xs" onclick={() => catalog.reload()}>{t('Try again')}</Button>
				</div>
			{:else if catalog.loading}
				<p class="text-muted-foreground border-t p-2 text-xs" role="status">{t('Loading…')}</p>
			{/if}
		</Command.Root>
	</Popover.Content>
</Popover.Root>
