<script lang="ts" module>
	export interface Option {
		value: string;
		label: string;
		/** A person, to show as one. */
		person?: boolean;
		/** Classes for a dot in front of it. */
		color?: string;
		kind?: string;
	}
</script>

<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevrons-up-down';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import { tick } from 'svelte';
	import IssueKind from '#lib/components/board/issue-kind.svelte';
	import MemberAvatar from '#lib/components/board/member-avatar.svelte';
	import { Badge } from '#lib/components/ui/badge/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Command from '#lib/components/ui/command/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		id?: string;
		/** What is chosen here. */
		label: string;
		options: Option[];
		value: string[];
		onselect: (value: string) => void;
		/** Any number of them can be chosen, so the list stays open. */
		multiple?: boolean;
		/** Shows the label and how many are chosen, as in a row of filters. */
		compact?: boolean;
		/** What is shown if nothing is chosen. */
		none?: string;
		disabled?: boolean;
		/** Makes an option of what was typed. */
		oncreate?: (name: string) => void;
	}

	let { id, label, options, value, onselect, multiple = false, compact = false, none = '', disabled = false, oncreate }: Props = $props();

	let open = $state(false);
	let typed = $state('');
	let trigger = $state<HTMLElement | null>(null);

	const chosen = $derived(options.filter((o) => value.includes(o.value)));
	const fresh = $derived(typed.trim());
	const creates = $derived(!!oncreate && !!fresh && !options.some((o) => o.label.toLowerCase() === fresh.toLowerCase()));

	/** Every word has to occur. The built-in search also accepts letters that are far apart. */
	function filter(_: string, search: string, keywords: string[] = []) {
		const text = keywords.join(' ').toLowerCase();
		return search.toLowerCase().split(/\s+/).every((word) => text.includes(word)) ? 1 : 0;
	}

	function close() {
		open = false;
		void tick().then(() => trigger?.focus());
	}

	function select(next: string) {
		if (!multiple) close();
		onselect(next);
	}
</script>

{#snippet mark(o: Option)}
	{#if o.person}<MemberAvatar id={o.value} name={o.label} />{:else if o.color}<span class={cn('size-2 shrink-0 rounded-full', o.color)}></span>{:else if o.kind}<IssueKind kind={o.kind} />{/if}
{/snippet}

<Popover.Root bind:open onOpenChange={() => (typed = '')}>
	<Popover.Trigger bind:ref={trigger}>
		{#snippet child({ props })}
			{#if compact}
				<Button {...props} {id} variant="outline" size="sm" {disabled} class={cn(!value.length && 'border-dashed')}>
					{label}
					{#if chosen.length === 1}<Badge variant="secondary" class="max-w-32"><span class="truncate">{chosen[0].label}</span></Badge>{:else if chosen.length}<Badge variant="secondary">{chosen.length}</Badge>{/if}
				</Button>
			{:else}
				<Button {...props} {id} variant="outline" size="sm" role="combobox" aria-expanded={open} aria-label="{label}: {chosen.map((o) => o.label).join(', ') || none}" {disabled} class="h-auto min-h-8 w-full justify-between font-normal">
					<span class="flex min-w-0 flex-wrap items-center gap-1">
						{#if multiple}
							{#each chosen as o (o.value)}<Badge variant="secondary">{@render mark(o)}{o.label}</Badge>{/each}
						{:else if chosen[0]}
							<span class="flex min-w-0 items-center gap-1.5">{@render mark(chosen[0])}<span class="truncate">{chosen[0].label}</span></span>
						{/if}
						{#if !chosen.length}<span class="text-muted-foreground">{none}</span>{/if}
					</span>
					<ChevronIcon class="text-muted-foreground" />
				</Button>
			{/if}
		{/snippet}
	</Popover.Trigger>
	<Popover.Content class="w-64 p-0" align="start">
		<Command.Root {filter}>
			<Command.Input placeholder={label} aria-label={label} bind:value={typed} />
			<Command.List class="mt-1">
				{#if !creates}<Command.Empty>{t('Nothing found.')}</Command.Empty>{/if}
				{#each options as o (o.value)}
					<Command.Item value={o.value || '-'} keywords={[o.label]} data-checked={value.includes(o.value)} onSelect={() => select(o.value)}>
						{@render mark(o)}<span class="min-w-0 truncate">{o.label}</span>
					</Command.Item>
				{/each}
				{#if creates}
					<Command.Item
						value="+ {fresh}"
						keywords={[fresh]}
						onSelect={() => {
							oncreate?.(fresh);
							close();
						}}><PlusIcon /><span class="min-w-0 truncate">{t('Create {name}', { name: fresh })}</span></Command.Item
					>
				{/if}
			</Command.List>
		</Command.Root>
	</Popover.Content>
</Popover.Root>
