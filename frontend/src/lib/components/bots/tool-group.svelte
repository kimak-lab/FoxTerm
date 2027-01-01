<script lang="ts">
	import ListIcon from '@lucide/svelte/icons/list-checks';
	import ToolLine from '#lib/components/bots/tool-line.svelte';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import { toolsText } from '#lib/domain/bots.ts';
	import type { BotItem } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** waits means that the bot needs an answer before it goes on, so nothing runs. */
	let { items, waits, onopen }: { items: readonly BotItem[]; waits: boolean; onopen: () => void } = $props();

	// What runs now is always in view, and what is done folds into one line as soon as there are two.
	const done = $derived(items.filter((i) => i.tool && i.tool.state !== 'running'));
	const running = $derived(items.filter((i) => i.tool?.state === 'running'));
	const failed = $derived(done.filter((i) => i.tool?.state === 'failed').length);
	let open = $state(false);
	let seen = $state(false);
</script>

{#if done.length > 1}
	<Trace.Collapsible
		bind:open={
			() => open,
			(now) => {
				open = now;
				seen ||= now;
				if (now) onopen();
			}
		}
	>
		<Trace.CollapsibleTrigger>
			<Trace.Line>
				<Trace.Icon><ListIcon /></Trace.Icon>
				<Trace.Title>{toolsText(done.map((i) => i.tool!))}</Trace.Title>
				{#if failed}<Trace.Description class="text-destructive">{t('Failed|tool')}</Trace.Description>{/if}
			</Trace.Line>
		</Trace.CollapsibleTrigger>
		<Trace.CollapsibleContent>
			{#if seen}
				<Trace.Root>
					{#each done as item (item.id)}<ToolLine {item} tool={item.tool!} {waits} {onopen} />{/each}
				</Trace.Root>
			{/if}
		</Trace.CollapsibleContent>
	</Trace.Collapsible>
{:else}
	{#each done as item (item.id)}<ToolLine {item} tool={item.tool!} {waits} {onopen} />{/each}
{/if}
{#each running as item (item.id)}<ToolLine {item} tool={item.tool!} {waits} {onopen} />{/each}
