<script lang="ts">
	import XIcon from '@lucide/svelte/icons/x';
	import { Clipboard } from '#lib/infra/desktop.ts';
	import { untrack } from 'svelte';
	import { SessionService } from '#lib/infra/backend.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { closeDraft, draftOf, writerName, type Draft } from '#lib/state/drafts.svelte.ts';
	import { visibleName } from '#lib/domain/names.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import type { Info } from '#lib/domain/types.ts';
	import { coverTerminal } from '#lib/state/terminal.ts';
	import { t, tm, tn } from '#lib/domain/i18n/index.ts';

	interface Props {
		terminal: Info;
		/** The computer of the terminal cannot be reached. */
		offline: boolean;
	}

	let { terminal: info, offline }: Props = $props();

	const uid = $props.id();
	const id = $derived(info.id);
	const computer = $derived(projects.computerOf(id));
	/** Whoever may only propose has no Send. */
	const maySend = $derived(projects.mayType(id));
	let draft = $state.raw<Draft>();
	let problem = $state('');
	let question = $state.raw<Question>();
	let height = $state(0);
	/** Why the last Send or Ask to send did nothing. */
	let refused = $state('');
	let busy = $state(false);

	const status = $derived(draft?.status);
	const readOnly = $derived(!status || status.connection !== 'online' || status.denied);
	/** Who else writes here, and then the user. */
	const writers = $derived.by(() => {
		const others = new Map((status?.cursors ?? []).map((c) => [c.who, visibleName(writerName(id, c))]));
		return [...others.values(), t('You')].join(', ');
	});
	const askers = $derived((status?.asks ?? []).filter((q) => !q.you).map((q) => visibleName(writerName(id, q))));
	const asked = $derived(!!status?.asks.some((q) => q.you));
	const request = $derived.by(() => {
		if (askers.length) return tn(askers.length, '{names} asks you to send this.', '{names} ask you to send this.', { names: askers.join(', ') });
		return asked ? t('You asked for this to be sent.') : '';
	});
	const note = $derived.by(() => {
		if (problem) return problem;
		if (!status || (status.connection === 'opening' && !status.error)) return t('Opening the draft…');
		if (status.connection !== 'online') {
			if (offline) return t('Not connected to {computer}. The draft is read-only until the connection is back.', { computer: computer?.name ?? '' });
			return t('The draft cannot be reached, so it is read-only. It is tried again. {error}', { error: tm(status.error) });
		}
		if (status.denied) return t('You can read this draft, but not write in it.');
		return draft?.full ? t('Not added: a draft can have 20,000 characters.') : '';
	});

	$effect(() => {
		const terminal = id;
		draftOf(terminal, untrack(() => info.name), `${uid}-note`).then(
			(d) => (draft = d),
			(e) => (problem = errorText(e))
		);
	});
	$effect(() => {
		const lost = offline;
		const link = draft?.link;
		untrack(() => (lost ? link?.disconnected() : link?.connected()));
	});
	// The names over the cursors are those of the list of people.
	$effect(() => {
		presence.of(id);
		const shown = draft;
		untrack(() => shown?.redraw());
	});
	// The terminal keeps its size, so that nothing changes for others. Its cursor stays above the draft.
	$effect(() => {
		const terminal = id;
		coverTerminal(terminal, height);
		return () => coverTerminal(terminal, 0);
	});

	/** How long after a change by someone else Send does nothing, because the user cannot have read it yet. */
	const JUST_CHANGED_MS = 1000;

	/** Runs one of the two, and says why it did nothing. */
	async function act(run: () => Promise<unknown>) {
		busy = true;
		refused = '';
		try {
			await run();
		} catch (e) {
			refused = errorText(e);
		} finally {
			busy = false;
		}
	}

	function send() {
		if (!draft || busy) return;
		const { link, view } = draft;
		// What is sent is what is here now. If the draft is anything else by then, nothing is sent.
		const seen = link.sendable();
		if (!seen || Date.now() - link.changedByOthers < JUST_CHANGED_MS) {
			refused = t('The draft has just changed. Look at it again, then choose Send.');
			return;
		}
		const args = { terminal: id, ...seen };
		const { scrollDOM } = view;
		if (link.othersWrote && scrollDOM.scrollHeight > scrollDOM.clientHeight + 1) {
			question = {
				title: t('Send text that is not all in view?'),
				description:
					view.state.doc.lines === 1
						? t('The draft has more text than fits here, and others wrote in it. Scroll through all of it before you send it.')
						: t('The draft has {count} lines, more than fits here, and others wrote in it. Scroll through all of it before you send it.', { count: view.state.doc.lines }),
				action: t('I have read it, send'),
				// After this dialog has closed, because another one can follow.
				run: async () => void setTimeout(() => post(args))
			};
			return;
		}
		post(args);
	}

	/** Sends exactly what the user saw, and asks about the input of the terminal if the host does. */
	function post(args: { terminal: string; draft: string; version: number; text: string }) {
		void act(async () => {
			try {
				await SessionService.SendDraft(args);
			} catch (e) {
				if ((e as { cause?: { code?: unknown } }).cause?.code !== 'leftover') throw e;
				question = {
					title: t('Is the input of the terminal empty?'),
					description: t(
						'Something was typed into this terminal before, which FoxTerm cannot see. It would be sent with the draft. Look at the terminal, and clear its input first.'
					),
					action: t('It is empty, send'),
					run: () => SessionService.SendDraft({ ...args, empty: true })
				};
				return;
			}
			draft?.view.focus();
		});
	}

	function ask() {
		const seen = draft?.link.sendable();
		if (!seen || busy) return;
		void act(() => SessionService.AskToSendDraft({ terminal: id, draft: seen.draft }));
	}

	function clear() {
		if (!draft) return;
		const { link, view } = draft;
		if (!link.othersWrote) {
			link.clear();
			return view.focus();
		}
		question = {
			title: t('Clear the shared draft?'),
			description: t('It has text that others wrote. It is taken away for everybody. Undo in the draft brings it back.'),
			action: t('Clear'),
			run: async () => link.clear()
		};
	}
</script>

<section
	data-draft
	bind:offsetHeight={height}
	aria-labelledby="{uid}-title"
	class="bg-card absolute inset-x-0 bottom-0 z-10 flex max-h-full min-h-0 flex-col gap-1 overflow-y-auto border-t px-2 py-1.5 text-xs shadow-lg"
>
	<div class="flex shrink-0 items-center gap-2">
		<h3 id="{uid}-title" class="min-w-0 flex-1 truncate font-medium">{t('Shared draft for {name}', { name: info.name })}</h3>
		<span class="text-muted-foreground min-w-0 max-w-1/2 truncate" title={writers}>{writers}</span>
		<Button variant="ghost" size="icon-xs" aria-label={t('Close the shared draft of {name}', { name: info.name })} title={t('Close (Escape)')} onclick={() => closeDraft(id)}>
			<XIcon />
		</Button>
	</div>
	{#if draft}
		{const shown = $derived(draft)}
		<div
			class="border-input focus-within:border-ring bg-background flex min-h-10 flex-col overflow-hidden rounded-md border font-mono"
			{@attach (node) => untrack(() => shown.attach(node))}
		></div>
	{/if}
	<!-- Always here, so that a screen reader announces what appears in it. -->
	<div class="shrink-0" role="status">
		{#if request}<p class="wrap-anywhere font-medium">{request}</p>{/if}
		{#if refused}<p class="text-destructive wrap-anywhere">{refused}</p>{/if}
		{#if note}<p class="wrap-anywhere">{note}</p>{/if}
	</div>
	{#if status?.aside}
		<div class="flex shrink-0 flex-col gap-1 rounded-md border bg-amber-500/10 px-2 py-1" role="group" aria-label={t('Your text that is not in the draft')}>
			<p>{t('The draft was replaced before all of your text arrived. Here is your version:')}</p>
			<!-- It can be scrolled with the keyboard. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre class="max-h-16 overflow-y-auto font-mono whitespace-break-spaces wrap-anywhere select-text" tabindex="0">{status.aside}</pre>
			<div class="flex justify-end gap-2">
				<Button variant="outline" size="xs" onclick={() => draft?.link.dismissAside()}>{t('Dismiss')}</Button>
				<Button size="xs" onclick={() => void Clipboard.SetText(status.aside)}>{t('Copy')}</Button>
			</div>
		</div>
	{/if}
	<div class="flex shrink-0 flex-wrap items-center justify-end gap-2">
		<p id="{uid}-note" class="min-w-40 flex-1">
			{t('Everybody sees this while you type.')}
			<span class="text-muted-foreground">
				{computer
					? t('It is not kept when FoxTerm on {computer} quits.', { computer: computer.name })
					: t('It is not kept when FoxTerm on this computer quits.')}
			</span>
		</p>
		<Button variant="outline" size="xs" aria-label={t('Clear the shared draft of {name}', { name: info.name })} disabled={readOnly || !!status?.empty} onclick={clear}>
			{t('Clear')}
		</Button>
		<Button
			variant="outline"
			size="xs"
			aria-label={t('Ask to send the shared draft of {name}', { name: info.name })}
			disabled={!status?.synced || status.empty || asked || busy}
			onclick={ask}
		>
			{t('Ask to send')}
		</Button>
		{#if maySend}
			<Button size="xs" aria-label={t('Send the shared draft of {name}', { name: info.name })} disabled={!status?.synced || status.empty || busy} onclick={send}>{t('Send')}</Button>
		{/if}
	</div>
</section>

{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
