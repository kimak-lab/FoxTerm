<script lang="ts">
	import MessagesIcon from '@lucide/svelte/icons/messages-square';
	import XIcon from '@lucide/svelte/icons/x';
	import { SessionService } from '#lib/infra/backend.ts';
	import type { Message } from '#lib/domain/types.ts';
	import { Button, buttonVariants } from '#lib/components/ui/button/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		id: string;
		/** How many messages of other agents wait for the session. */
		count: number;
		/** Whether the session is on this computer. Only then they can be looked at. */
		local: boolean;
	}

	let { id, count, local }: Props = $props();

	let open = $state(false);
	let messages = $state.raw<Message[]>([]);
	let error = $state('');

	const label = $derived(t('{count} messages from other agents are waiting', { count }));

	async function load() {
		try {
			messages = (await SessionService.Messages(id)) ?? [];
			error = '';
		} catch (e) {
			error = errorText(e);
		}
	}

	$effect(() => {
		void count;
		if (open) void load();
	});

	async function remove(message: string) {
		try {
			await SessionService.CancelMessage(id, message);
			await load();
		} catch (e) {
			await load();
			error = errorText(e);
		}
	}
</script>

{#if local}
	<div data-action class="flex shrink-0">
		<Popover.Root bind:open>
			<Popover.Trigger class={buttonVariants({ variant: 'ghost', size: 'xs', class: 'gap-1 px-1 text-blue-600 dark:text-blue-400' })} aria-label={label} title={label}>
				<MessagesIcon class="size-3.5" />{count}
			</Popover.Trigger>
			<Popover.Content align="start" class="grid max-h-80 w-80 grid-cols-1 gap-2 overflow-y-auto text-xs">
				<h3 class="text-sm font-medium">{t('Waiting messages')}</h3>
				<p class="text-muted-foreground">{t('They are sent one by one, each time the session is ready.')}</p>
				{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
				<ul class="grid grid-cols-1 gap-2">
					{#each messages as message (message.id)}
						<li class="rounded-md border p-2">
							<div class="flex items-center gap-2">
								<span class="min-w-0 flex-1 truncate font-medium">{t('From {session}', { session: message.from })}</span>
								<Button variant="ghost" size="icon-xs" aria-label={t('Remove the message from {session}', { session: message.from })} onclick={() => remove(message.id)}><XIcon /></Button>
							</div>
							<p class="max-h-32 overflow-y-auto whitespace-pre-wrap wrap-anywhere select-text">{message.text}</p>
						</li>
					{:else}
						<li class="text-muted-foreground">{t('No messages are waiting.')}</li>
					{/each}
				</ul>
			</Popover.Content>
		</Popover.Root>
	</div>
{:else}
	<span class="flex shrink-0 items-center gap-1 text-blue-600 dark:text-blue-400" title={label}>
		<MessagesIcon class="size-3.5" /><span aria-hidden="true">{count}</span><span class="sr-only">{label}</span>
	</span>
{/if}
