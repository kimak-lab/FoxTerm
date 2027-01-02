<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import { untrack } from 'svelte';
	import BotAvatar from '#lib/components/bots/bot-avatar.svelte';
	import BotChat from '#lib/components/bots/bot-chat.svelte';
	import BotForm from '#lib/components/bots/bot-form.svelte';
	import BotList from '#lib/components/bots/bot-list.svelte';
	import SyncQuestion from '#lib/components/bots/sync-question.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import { examples } from '#lib/domain/bots.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** Below this, there is only room for the list or for the chat. */
	const NARROW = 640;

	let width = $state(0);
	const narrow = $derived(width > 0 && width < NARROW);
	const chatShown = $derived(!!bots.bot && (!narrow || bots.inChat));

	$effect(() => {
		if (bots.loaded) return untrack(() => bots.show());
	});
	$effect(() => {
		bots.visible = chatShown;
		return () => (bots.visible = false);
	});
</script>

<p class="sr-only" aria-live="polite">{bots.announcement}</p>

<div class="flex h-full min-h-0 flex-col" bind:clientWidth={width}>
	{#if bots.loaded && bots.mayAsk}<SyncQuestion />{/if}
	<div class="min-h-0 flex-1">
	{#if !bots.loaded}<!-- It takes a moment, in which an empty list would be wrong. -->
	{:else if !bots.list.length}
		<Empty.Root class="h-full overflow-y-auto">
			<Empty.Header>
				<Empty.Media variant="icon"><BotIcon /></Empty.Media>
				<Empty.Title>{t('Make your first bot')}</Empty.Title>
				<Empty.Description>{t('A bot is a helper with a name and a role that it keeps. It works with the Claude Code or Codex of this computer, and asks you before it changes anything.')}</Empty.Description>
			</Empty.Header>
			<Empty.Content class="max-w-2xl">
				<div class="grid w-full gap-3 sm:grid-cols-3">
					{#each examples() as x (x.name)}
						<button
							type="button"
							class="hover:bg-muted focus-visible:ring-ring grid justify-items-start gap-2 rounded-lg border p-4 text-left outline-hidden transition-colors focus-visible:ring-2"
							onclick={() => (bots.form = { start: { name: x.name, color: x.color, role: x.role } })}
						>
							<BotAvatar name={x.name} color={x.color} />
							<span class="text-sm font-medium">{x.title}</span>
							<span class="text-muted-foreground text-xs">{x.text}</span>
						</button>
					{/each}
				</div>
				<Button variant="outline" onclick={() => (bots.form = {})}>{t('Start from scratch')}</Button>
			</Empty.Content>
		</Empty.Root>
	{:else if narrow}
		{#if bots.bot && bots.inChat}{#key bots.bot.id}<BotChat bot={bots.bot} narrow />{/key}{:else}<BotList />{/if}
	{:else}
		<Resizable.PaneGroup direction="horizontal" autoSaveId="bots">
			<Resizable.Pane defaultSize={30} minSize={20} maxSize={50}><BotList /></Resizable.Pane>
			<Resizable.Handle withHandle aria-label={t('Resize the list of bots')} />
			<Resizable.Pane minSize={50}>
				{#if bots.bot}{#key bots.bot.id}<BotChat bot={bots.bot} narrow={false} />{/key}{/if}
			</Resizable.Pane>
		</Resizable.PaneGroup>
	{/if}
	</div>
</div>

{#if bots.form}<BotForm {...bots.form} onclose={() => (bots.form = undefined)} />{/if}
