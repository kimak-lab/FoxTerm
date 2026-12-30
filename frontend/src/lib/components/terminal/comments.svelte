<script lang="ts">
	import QuoteIcon from '@lucide/svelte/icons/text-quote';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { tick, untrack } from 'svelte';
	import { SessionService } from '#lib/infra/backend.ts';
	import type { Comment, CommentThread, Info } from '#lib/domain/types.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import { comments } from '#lib/state/comments.svelte.ts';
	import { deleteLabel, groupThreads, MAX_QUOTE, MAX_TEXT, textPieces, writerName } from '#lib/domain/comments.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { openLink } from '#lib/state/terminal.ts';
	import { formatDateTime, formatNumber, t } from '#lib/domain/i18n/index.ts';

	interface Props {
		terminal: Info;
		/** The computer of the terminal cannot be reached. */
		offline: boolean;
	}

	let { terminal: info, offline }: Props = $props();

	const uid = $props.id();
	const id = $derived(info.id);
	const computer = $derived(projects.computerOf(id)?.name ?? '');
	const writing = $derived(comments.writing(info));
	/** Changes with every change of the comments of this terminal. */
	const version = $derived(comments.of(id)?.version ?? 0);
	const supported = $derived(comments.supported(id));

	let threads = $state.raw<CommentThread[]>();
	/** Why the comments could not be read, and why the last change was not made. */
	let unread = $state('');
	let refused = $state('');
	let busy = $state(false);
	let showResolved = $state(false);
	let question = $state.raw<Question>();
	let box = $state<HTMLTextAreaElement | null>(null);
	const groups = $derived(groupThreads(threads ?? []));

	let reads = 0;
	let again: ReturnType<typeof setTimeout> | undefined;
	async function read(terminal: string) {
		const mine = ++reads;
		clearTimeout(again);
		try {
			const list = await SessionService.Comments(terminal);
			if (mine !== reads) return;
			threads = list.threads ?? [];
			unread = '';
		} catch (e) {
			if (mine !== reads) return;
			unread = errorText(e);
			again = setTimeout(() => void read(terminal), 2000);
		}
	}
	$effect(() => {
		void version;
		const terminal = id;
		if (!supported || offline) return;
		untrack(() => void read(terminal));
		return () => clearTimeout(again);
	});

	$effect(() => {
		if (box && untrack(() => comments.takeFocus(id))) box.focus();
	});

	/** Makes a change, and says why it was not made. Returns whether it was. */
	async function act(change: () => Promise<unknown>) {
		busy = true;
		refused = '';
		try {
			await change();
			return true;
		} catch (e) {
			refused = errorText(e);
			return false;
		} finally {
			busy = false;
		}
	}

	async function add() {
		const to = writing;
		const { text, quote } = to;
		if (busy || !text.trim() || offline) return;
		if (await act(() => SessionService.AddComment({ terminal: id, text, quote }))) {
			// What was typed meanwhile stays.
			if (to.text === text) to.text = '';
			if (to.quote === quote) to.quote = '';
			box?.focus();
		}
	}

	async function reply(thread: CommentThread) {
		const to = writing;
		const text = to.reply;
		if (busy || !text.trim() || offline) return;
		if (await act(() => SessionService.AddComment({ terminal: id, thread: thread.id, text }))) {
			if (to.replyTo === thread.id && to.reply === text) to.reply = to.replyTo = '';
			await tick();
			document.getElementById(`${uid}-reply-${thread.id}`)?.focus();
		}
	}

	async function startReply(thread: CommentThread) {
		if (writing.replyTo !== thread.id) writing.reply = '';
		writing.replyTo = thread.id;
		await tick();
		document.getElementById(`${uid}-replying`)?.focus();
	}

	async function resolve(thread: CommentThread) {
		const resolved = !thread.resolved;
		if (await act(() => SessionService.ResolveComment({ terminal: id, thread: thread.id, resolved }))) {
			// The button moves with its thread, and is gone if the resolved ones are hidden.
			if (resolved && !showResolved) box?.focus();
		}
	}

	function remove(thread: CommentThread, c: Comment) {
		const terminal = id;
		question = {
			title: t('Delete this comment?'),
			description: t('It is deleted for everybody, and cannot be brought back.'),
			action: t('Delete'),
			run: () => SessionService.DeleteComment({ terminal, thread: thread.id, comment: c.id })
		};
	}

	/** Ctrl+Enter, or Command+Enter, adds what is written. */
	const submits = (e: KeyboardEvent) => e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing;

	function keydown(e: KeyboardEvent) {
		// Not the Escape that ends the input of a character, or what a dialog has used.
		if (e.key !== 'Escape' || e.isComposing || e.defaultPrevented) return;
		e.preventDefault();
		comments.close(id);
	}
</script>

{#snippet shown(text: string)}
	{#each textPieces(text) as piece, i (i)}
		{#if piece.kind === 'link'}
			<!-- Its text is the address that is opened. A plain link would lead the window away. -->
			<button type="button" class="cursor-pointer text-left text-blue-700 underline underline-offset-2 dark:text-blue-400" onclick={(e) => openLink(id)(e, piece.url)}>
				{piece.text}
			</button>
		{:else if piece.kind === 'mark'}
			<span class="rounded-sm border border-amber-500/70 px-0.5 font-mono text-amber-700 dark:text-amber-300" title={t('Hidden character {code}', { code: piece.text })}>
				<span class="sr-only">{t('Hidden character {code}').split('{code}')[0]}</span>{piece.text}
			</span>
		{:else}{piece.text}{/if}
	{/each}
{/snippet}

{#snippet one(thread: CommentThread)}
	<li class="bg-background flex flex-col gap-1.5 rounded-md border p-2">
		{#if thread.quote}
			<!-- It can be scrolled with the keyboard. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<blockquote class="text-muted-foreground max-h-24 shrink-0 overflow-auto border-l-2 pl-2 font-mono whitespace-pre-wrap wrap-anywhere select-text" tabindex="0" aria-label={t('Quoted text')}>{@render shown(thread.quote)}</blockquote>
		{/if}
		{#each thread.comments ?? [] as c (c.id)}
			<article class="flex flex-col gap-0.5">
				<div class="flex items-center gap-1">
					<p class="min-w-0 flex-1 wrap-anywhere">
						<span class="font-medium">{writerName(c.author, computer)}</span>
						<span class="text-muted-foreground">· <time datetime={new Date(c.at).toISOString()}>{formatDateTime(c.at)}</time></span>
					</p>
					{#if c.mayDelete}
						<Button variant="ghost" size="icon-xs" class="shrink-0" aria-label={deleteLabel(c, computer)} title={t('Delete')} disabled={offline} onclick={() => remove(thread, c)}>
							<TrashIcon />
						</Button>
					{/if}
				</div>
				{#if c.deleted}
					<p class="text-muted-foreground italic">{t('This comment was deleted.')}</p>
				{:else}
					<p class="whitespace-pre-wrap wrap-anywhere select-text">{@render shown(c.text)}</p>
				{/if}
			</article>
		{/each}
		{#if thread.resolvedBy}
			<p class="text-muted-foreground wrap-anywhere">{t('Resolved by {name}', { name: writerName(thread.resolvedBy, computer) })}</p>
		{/if}
		{#if writing.replyTo === thread.id}
			<div class="flex flex-col gap-1.5">
				<Textarea
					id="{uid}-replying"
					class="min-h-12 px-2 py-1 text-xs md:text-xs"
					aria-label={t('Reply')}
					maxlength={MAX_TEXT}
					bind:value={writing.reply}
					onkeydown={(e) => {
						if (submits(e)) void reply(thread);
					}}
				/>
				<div class="flex justify-end gap-2">
					<Button variant="outline" size="xs" onclick={() => (writing.replyTo = '')}>{t('Cancel')}</Button>
					<Button size="xs" disabled={busy || offline || !writing.reply.trim()} onclick={() => reply(thread)}>{t('Reply')}</Button>
				</div>
			</div>
		{:else}
			<div class="flex justify-end gap-2">
				<Button variant="ghost" size="xs" id="{uid}-reply-{thread.id}" disabled={offline} onclick={() => startReply(thread)}>{t('Reply')}</Button>
				<Button variant="outline" size="xs" disabled={busy || offline} onclick={() => resolve(thread)}>{thread.resolved ? t('Reopen') : t('Resolve')}</Button>
			</div>
		{/if}
	</li>
{/snippet}

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section
	data-comments
	aria-labelledby="{uid}-title"
	class="bg-card absolute inset-y-0 right-0 z-20 flex w-80 max-w-full flex-col gap-1.5 overflow-y-auto border-l px-2 py-1.5 text-xs shadow-lg"
	onkeydown={keydown}
>
	<div class="flex shrink-0 items-center gap-2">
		<h3 id="{uid}-title" class="min-w-0 flex-1 truncate font-medium">{t('Comments on {name}', { name: info.name })}</h3>
		<Button variant="ghost" size="icon-xs" aria-label={t('Close the comments on {name}', { name: info.name })} title={t('Close (Escape)')} onclick={() => comments.close(id)}>
			<XIcon />
		</Button>
	</div>
	<!-- It can be scrolled with the keyboard. -->
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div class="flex min-h-24 flex-1 flex-col gap-1.5 overflow-y-auto" tabindex="0" role="group" aria-label={t('Comments')}>
		{#if threads && !threads.length}
			<p class="text-muted-foreground">{t('No comments yet.')}</p>
		{/if}
		{#if groups.open.length}
			<ul class="flex flex-col gap-1.5">
				{#each groups.open as thread (thread.id)}{@render one(thread)}{/each}
			</ul>
		{/if}
		{#if groups.resolved.length}
			<Button variant="ghost" size="xs" class="self-start" aria-expanded={showResolved} onclick={() => (showResolved = !showResolved)}>
				{showResolved ? t('Hide resolved ({count})', { count: groups.resolved.length }) : t('Show resolved ({count})', { count: groups.resolved.length })}
			</Button>
			{#if showResolved}
				<ul class="flex flex-col gap-1.5">
					{#each groups.resolved as thread (thread.id)}{@render one(thread)}{/each}
				</ul>
			{/if}
		{/if}
	</div>
	<!-- Always here, so that a screen reader announces what appears in it. -->
	<div class="shrink-0" role="status">
		{#if offline}<p class="wrap-anywhere">{t('Not connected to {computer}. Comments can be read and written once the connection is back.', { computer })}</p>{/if}
		{#if unread && !offline}<p class="text-destructive wrap-anywhere">{unread}</p>{/if}
		{#if refused}<p class="text-destructive wrap-anywhere">{refused}</p>{/if}
		{#if !threads && !unread && !offline}<p>{t('Reading the comments…')}</p>{/if}
	</div>
	<div class="flex shrink-0 flex-col gap-1.5 border-t pt-1.5">
		{#if writing.quote}
			<div class="flex items-start gap-1">
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<blockquote class="text-muted-foreground max-h-16 min-w-0 flex-1 overflow-auto border-l-2 pl-2 font-mono whitespace-pre-wrap wrap-anywhere" tabindex="0" aria-label={t('Quote of the new comment')}>{@render shown(writing.quote)}</blockquote>
				<Button variant="ghost" size="icon-xs" aria-label={t('Remove the quote')} title={t('Remove the quote')} onclick={() => (writing.quote = '')}>
					<XIcon />
				</Button>
			</div>
			{#if writing.cut}<p class="text-muted-foreground">{t('Only the first {count} characters are quoted.', { count: formatNumber(MAX_QUOTE) })}</p>{/if}
		{/if}
		<Textarea
			bind:ref={box}
			class="max-h-32 min-h-12 px-2 py-1 text-xs md:text-xs"
			aria-label={t('New comment on {name}', { name: info.name })}
			aria-describedby="{uid}-note"
			placeholder={t('Write a comment')}
			maxlength={MAX_TEXT}
			bind:value={writing.text}
			onkeydown={(e) => {
				if (submits(e)) void add();
			}}
		/>
		<p id="{uid}-note" class="text-muted-foreground">
			{computer
				? t('Kept on {computer} until deleted. Nothing is sent to the terminal.', { computer })
				: t('Kept on this computer until deleted. Nothing is sent to the terminal.')}
		</p>
		<div class="flex flex-wrap justify-end gap-2">
			<Button variant="ghost" size="xs" class="mr-auto" disabled={!comments.selected(id)} onclick={() => comments.quote(info)}>
				<QuoteIcon /> {t('Quote selection')}
			</Button>
			<Button size="xs" aria-label={t('Add the comment on {name}', { name: info.name })} disabled={busy || offline || !writing.text.trim()} onclick={add}>{t('Comment')}</Button>
		</div>
	</div>
</section>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
