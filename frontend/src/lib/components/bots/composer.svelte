<script lang="ts">
	import FolderIcon from '@lucide/svelte/icons/folder';
	import FolderLockIcon from '@lucide/svelte/icons/folder-lock';
	import LockIcon from '@lucide/svelte/icons/lock';
	import SendIcon from '@lucide/svelte/icons/arrow-up';
	import StopIcon from '@lucide/svelte/icons/square';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import * as Item from '#lib/components/ui/item/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import ContinueChat from '#lib/components/bots/continue-chat.svelte';
	import { closedText, localText, modes } from '#lib/domain/bots.ts';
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
	const elsewhere = $derived(!!chat && ['elsewhere', 'folder'].includes(chat.closed as string));
	const local = $derived(chat && bots.sync ? localText(chat, bots.sync, bots.server) : '');
	const mode = $derived(modes(bot.kind).find((m) => m.value === bot.mode)?.label ?? '');
	const maySend = $derived(!busy && !bots.untrusted && !!text.trim());

	let box = $state<HTMLTextAreaElement | null>(null);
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
		if (stopping) return;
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

{#if chat && elsewhere}
	{#key chat.id}<ContinueChat {bot} {chat} />{/key}
{:else if chat?.closed}
	<Item.Root variant="muted" size="sm">
		<Item.Media variant="icon"><LockIcon /></Item.Media>
		<Item.Content><p>{closedText(chat.closed)}</p></Item.Content>
		<Item.Actions><Button variant="outline" size="sm" onclick={() => bots.newChat()}>{t('New chat')}</Button></Item.Actions>
	</Item.Root>
{:else}
	{#if bots.untrusted}
		<Item.Root variant="outline" size="sm" class="mb-2 border-amber-500/60 bg-amber-500/10">
			<Item.Media variant="icon" class="self-start text-amber-600 dark:text-amber-400"><FolderLockIcon /></Item.Media>
			<Item.Content class="min-w-60">
				<p class="text-xs leading-relaxed wrap-anywhere">{t('Bots will follow the settings and hooks in {folder}, which can run programs. Trust it only if you know who wrote them.', { folder: bots.untrusted.path })}</p>
				<p class="text-xs">{t('Permission')}: {mode}</p>
			</Item.Content>
			<Item.Actions><Button variant="outline" size="sm" disabled={trusting} onclick={trust}>{t('Trust this folder')}</Button></Item.Actions>
		</Item.Root>
	{/if}
	<InputGroup.Root class="rounded-xl">
		<InputGroup.Textarea
			bind:ref={box}
			data-bot-message
			bind:value={bots.draft}
			{onkeydown}
			rows={1}
			class="min-h-0 w-full px-3 pt-3 pb-1 text-sm leading-5"
			placeholder={t('Message {name}…', { name: bot.name })}
			aria-label={t('Message to {name}', { name: bot.name })}
			aria-describedby="{uid}-hint"
		/>
		<!-- Next to the buttons, a click is for the text. -->
		<InputGroup.Addon
			align="block-end"
			class="p-1.5"
			onclick={(e) => {
				if (!(e.target as HTMLElement).closest('button')) box?.focus();
			}}
		>
			{#if chat}
				<Popover.Root>
					<Popover.Trigger>
						{#snippet child({ props })}
							<InputGroup.Button {...props} size="sm" class="text-muted-foreground max-w-60 min-w-0 font-normal" aria-label={t('Works in {place}', { place })}>
								<LockIcon class="size-3.5" /> <span class="truncate">{place}</span>
							</InputGroup.Button>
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
					<Select.Trigger size="sm" class="hover:bg-muted dark:hover:bg-muted/50 max-w-60 min-w-0 border-transparent bg-transparent shadow-none dark:bg-transparent" aria-label={t('Works in')} title={bots.project?.path ?? t('The bot works in an empty folder of its own.')}>
						<FolderIcon class="size-3.5" /><Select.Value />
					</Select.Trigger>
					<Select.Content>
						{#each places as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
			{/if}
			<p id="{uid}-hint" class="min-w-0 flex-1 truncate text-right text-xs font-normal">
				{#if busy && text.trim()}{chat?.status === 'asking' ? t('Answer {name} first, above.', { name: bot.name }) : t('You can send this when {name} is done.', { name: bot.name })}{:else if !busy}<span class="max-lg:sr-only">{t('Enter to send, Shift+Enter for a new line')}</span>{/if}
			</p>
			<!-- Not disabled: that would take the focus away, and make the whole box look disabled. -->
			{#if busy}
				<InputGroup.Button variant="outline" size="icon-sm" class="rounded-full aria-disabled:opacity-50" aria-disabled={stopping} aria-label={t('Stop {name}', { name: bot.name })} title={t('Stop')} onclick={stop}><StopIcon class="size-3 fill-current" /></InputGroup.Button>
			{:else}
				<InputGroup.Button variant="default" size="icon-sm" class="rounded-full aria-disabled:opacity-50" aria-disabled={!maySend || sending} aria-label={t('Send')} title={t('Send')} onclick={send}><SendIcon /></InputGroup.Button>
			{/if}
		</InputGroup.Addon>
	</InputGroup.Root>
	{#if local}<p class="text-muted-foreground mt-1.5 px-1 text-xs wrap-anywhere">{local}</p>{/if}
{/if}
