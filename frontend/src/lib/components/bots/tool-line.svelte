<script lang="ts">
	import Changes from '#lib/components/bots/changes.svelte';
	import ToolIcon from '#lib/components/bots/tool-icon.svelte';
	import * as Trace from '#lib/components/ui/trace/index.js';
	import { didText, doingText, toolDetail, toolState } from '#lib/domain/bots.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { BotItem, BotTool } from '#lib/domain/types.ts';
	import { BotService } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** waits means that the bot needs an answer before it goes on, so nothing runs. */
	let { item, tool, waits, onopen }: { item: BotItem; tool: BotTool; waits: boolean; onopen: () => void } = $props();

	let open = $state(false);
	/** What was never opened is not made, because it would fetch the output. What is closed again stays, so that it can fold up. */
	let seen = $state(false);

	const running = $derived(tool.state === 'running');
	const detail = $derived(toolDetail(tool));
</script>

{#snippet line()}
	<Trace.Line status={running ? (waits ? undefined : 'running') : tool.state === 'failed' ? 'error' : undefined}>
		<Trace.Icon><ToolIcon action={tool.action} /></Trace.Icon>
		<Trace.Title title={detail}>
			{#if running}{waits ? t('Waits for your answer: {what}', { what: detail }) : doingText(tool)}{:else}{didText(tool)} <span class="font-mono text-xs">{detail}</span>{/if}
		</Trace.Title>
		{#if !running && toolState(tool)}<Trace.Description class={tool.state === 'failed' ? 'text-destructive' : 'text-muted-foreground'}>{toolState(tool)}</Trace.Description>{/if}
	</Trace.Line>
{/snippet}

{#if !running && (tool.hasOutput || tool.cut || tool.changes?.length || tool.message)}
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
		<Trace.CollapsibleTrigger>{@render line()}</Trace.CollapsibleTrigger>
		<Trace.CollapsibleContent class="grid gap-2">
			{#if seen && tool.changes?.length}<Changes changes={tool.changes} />{/if}
			{#if seen && tool.message}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<pre class="bg-muted/60 text-foreground max-h-72 overflow-auto rounded-md border p-2.5 font-mono text-xs whitespace-pre-wrap wrap-anywhere select-text" role="region" aria-label={t('Message that was sent')} tabindex="0">{tool.message}</pre>
			{/if}
			{#if tool.cut && !tool.hasOutput}<p class="text-xs">{t('This was too large to keep.')}</p>{/if}
			{#if seen && tool.hasOutput}
				{#await BotService.Output(bots.chatId, item.id)}
					<p class="text-xs" role="status">{t('Loading…')}</p>
				{:then output}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre class="bg-muted/60 text-foreground max-h-72 overflow-auto rounded-md border p-2.5 font-mono text-xs whitespace-pre-wrap wrap-anywhere select-text" role="region" aria-label={t('Output of the tool')} tabindex="0">{output}</pre>
					{#if tool.cut}<p class="text-xs">{t('Only the beginning is kept.')}</p>{/if}
				{:catch e}
					<p class="text-destructive text-xs wrap-anywhere" role="alert">{errorText(e)}</p>
				{/await}
			{/if}
		</Trace.CollapsibleContent>
	</Trace.Collapsible>
{:else}
	{@render line()}
{/if}
