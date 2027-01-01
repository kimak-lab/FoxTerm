<script lang="ts">
	import PlusIcon from '@lucide/svelte/icons/plus';
	import BotAvatar from '#lib/components/bots/bot-avatar.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { chatToOpen, requestSummary, stateText } from '#lib/domain/bots.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';
</script>

<div class="flex h-full flex-col">
	<div class="flex h-12 shrink-0 items-center gap-2 border-b pr-2 pl-3">
		<h3 class="flex-1 text-sm font-medium">{t('Bots')}</h3>
		<Button variant="ghost" size="icon-sm" aria-label={t('New bot')} title={t('New bot')} onclick={() => (bots.form = {})}><PlusIcon /></Button>
	</div>
	<ul class="min-h-0 flex-1 overflow-y-auto p-1.5">
		{#each bots.list as b (b.id)}
			{const chat = $derived(chatToOpen(b))}
			{const unread = $derived(!!b.chats?.some((c) => c.unread))}
			{const asks = $derived(b.status === 'asking')}
			<li>
				<button
					type="button"
					class="hover:bg-muted focus-visible:ring-ring aria-current:bg-muted flex w-full items-center gap-2.5 rounded-md px-2 py-2 text-left outline-hidden focus-visible:ring-2"
					aria-current={b.id === bots.bot?.id || undefined}
					onclick={() => void bots.select(b)}
				>
					<BotAvatar name={b.name} color={b.color} />
					<span class="min-w-0 flex-1">
						<span class="flex items-baseline gap-2">
							<span class={cn('min-w-0 flex-1 truncate text-sm', unread || asks ? 'font-semibold' : 'font-medium')}>{b.name}</span>
							<span
								class={cn(
									'shrink-0 text-xs tabular-nums',
									asks ? 'font-medium text-amber-700 dark:text-amber-400' : b.status === 'working' ? 'text-blue-600 dark:text-blue-400' : b.status === 'idle' && chat?.failed ? 'text-destructive' : 'text-muted-foreground'
								)}>{stateText(b.status, chat)}</span
							>
						</span>
						<span class="flex items-center gap-2">
							<span class={cn('min-w-0 flex-1 truncate text-xs', unread ? 'text-foreground' : 'text-muted-foreground')}>{chat?.request ? requestSummary(chat.request) : chat?.preview || t('No messages yet')}</span>
							{#if unread}<span class="bg-primary size-2 shrink-0 rounded-full" title={t('Not read yet')}><span class="sr-only">{t('Not read yet')}</span></span>{/if}
						</span>
					</span>
				</button>
			</li>
		{/each}
	</ul>
</div>
