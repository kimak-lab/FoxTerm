<script lang="ts">
	import FolderIcon from '@lucide/svelte/icons/folder';
	import LockIcon from '@lucide/svelte/icons/lock';
	import SendIcon from '@lucide/svelte/icons/arrow-up';
	import StopIcon from '@lucide/svelte/icons/square';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { closedText } from '#lib/domain/bots.ts';
	import type { BotView } from '#lib/domain/types.ts';
	import { BotService } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { bot }: { bot: BotView } = $props();

	/** The value of a select cannot be empty. */
	const NONE = 'none';
	/** As many lines as the box grows to. */
	const LINES = 8;

	const uid = $props.id();
	const chat = $derived(bots.chat);
	const busy = $derived(!!chat && chat.status !== 'idle');
	const places = $derived([{ value: NONE, label: t('No project') }, ...projects.local.map((p) => ({ value: p.id, label: p.name }))]);
	const place = $derived(bots.place ? (bots.project?.name ?? t('A project that is gone')) : t('No project'));
	const text = $derived(bots.draft);
	const maySend = $derived(!busy && !bots.untrusted && !!text.trim());

	let box = $state<HTMLTextAreaElement>();
	let sending = $state(false);
	let stopping = $state(false);
	let trusting = $state(false);

	$effect(() => {
		if (!busy) stopping = false;
	});

	// Not every system lets a text area grow by itself.
	$effect(() => {
		void text;
		if (!box) return;
		box.style.height = 'auto';
		const { lineHeight, paddingTop, paddingBottom } = getComputedStyle(box);
		const most = parseFloat(lineHeight) * LINES + parseFloat(paddingTop) + parseFloat(paddingBottom);
		box.style.height = `${Math.min(box.scrollHeight, most)}px`;
	});

	// Who chooses a bot wants to write to it.
	$effect(() => {
		void bots.chatId;
		void bot.id;
		if (!document.querySelector('[role=dialog], [role=alertdialog]')) box?.focus({ preventScroll: true });
	});

	async function send() {
		if (!maySend || sending) return;
		sending = true;
		await bots.send();
		sending = false;
	}

	function onkeydown(e: KeyboardEvent) {
		// Enter also ends a word of an input method. Safari says so only by the code.
		if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.keyCode === 229) return;
		e.preventDefault();
		void send();
	}

	async function stop() {
		stopping = true;
		await bots.attempt(() => BotService.Stop(bots.chatId));
	}

	async function trust() {
		const project = bots.untrusted;
		if (!project) return;
		trusting = true;
		await bots.attempt(() => BotService.Trust(project.id));
		trusting = false;
		box?.focus();
	}
</script>

{#if chat?.closed}
	<div class="bg-muted/50 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
		<p class="min-w-0 flex-1">{closedText(chat.closed)}</p>
		<Button variant="outline" size="sm" onclick={() => bots.newChat()}>{t('New chat')}</Button>
	</div>
{:else}
	{#if bots.untrusted}
		<div class="mb-2 flex flex-wrap items-center gap-2 rounded-lg border border-amber-500/60 bg-amber-500/10 px-3 py-2 text-xs">
			<p class="min-w-60 flex-1 wrap-anywhere">{t('Bots will follow the settings and hooks in {folder}, which can run programs. Trust it only if you know who wrote them.', { folder: bots.untrusted.path })}</p>
			<Button variant="outline" size="sm" disabled={trusting} onclick={trust}>{t('Trust this folder')}</Button>
		</div>
	{/if}
	<div class="border-input focus-within:border-ring focus-within:ring-ring/50 dark:bg-input/30 rounded-xl border transition-colors focus-within:ring-3">
		<textarea
			bind:this={box}
			data-bot-message
			bind:value={bots.draft}
			{onkeydown}
			rows={1}
			class="placeholder:text-muted-foreground block w-full resize-none bg-transparent px-3 pt-2.5 pb-1 text-sm leading-5 outline-hidden"
			placeholder={t('Message {name}…', { name: bot.name })}
			aria-label={t('Message to {name}', { name: bot.name })}
			aria-describedby="{uid}-hint"></textarea>
		<div class="flex items-center gap-2 p-1.5">
			{#if chat}
				<Popover.Root>
					<Popover.Trigger>
						{#snippet child({ props })}
							<Button {...props} variant="ghost" size="sm" class="text-muted-foreground max-w-60 min-w-0 font-normal" aria-label={t('Works in {place}', { place })}>
								<LockIcon class="size-3.5" /> <span class="truncate">{place}</span>
							</Button>
						{/snippet}
					</Popover.Trigger>
					<Popover.Content align="start" class="grid w-80 gap-3 text-sm">
						<p>{t('A chat stays in one folder, because the bot remembers what it has seen there. Start a new chat to work in another project.')}</p>
						{#if bots.project}<p class="text-muted-foreground font-mono text-xs wrap-anywhere select-text">{bots.project.path}</p>{/if}
						<Button variant="outline" size="sm" class="justify-self-start" onclick={() => bots.newChat()}>{t('New chat')}</Button>
					</Popover.Content>
				</Popover.Root>
			{:else}
				<Select.Root type="single" items={places} bind:value={() => bots.place || NONE, (v) => (bots.place = v === NONE ? '' : v)}>
					<Select.Trigger size="sm" class="max-w-60 min-w-0 border-transparent bg-transparent shadow-none dark:bg-transparent" aria-label={t('Works in')} title={bots.project?.path ?? t('The bot works in an empty folder of its own.')}>
						<FolderIcon class="size-3.5" /><Select.Value />
					</Select.Trigger>
					<Select.Content>
						{#each places as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
			{/if}
			<p id="{uid}-hint" class="text-muted-foreground min-w-0 flex-1 truncate text-right text-xs">
				{#if busy && text.trim()}{chat?.status === 'asking' ? t('Answer {name} first, above.', { name: bot.name }) : t('You can send this when {name} is done.', { name: bot.name })}{:else if !busy}<span class="max-lg:sr-only">{t('Enter to send, Shift+Enter for a new line')}</span>{/if}
			</p>
			{#if busy}
				<Button variant="outline" size="icon-sm" class="rounded-full" disabled={stopping} aria-label={t('Stop {name}', { name: bot.name })} title={t('Stop')} onclick={stop}><StopIcon class="size-3 fill-current" /></Button>
			{:else}
				<Button size="icon-sm" class="rounded-full" disabled={!maySend || sending} aria-label={t('Send')} title={t('Send')} onclick={send}><SendIcon /></Button>
			{/if}
		</div>
	</div>
{/if}
