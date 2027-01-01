<script lang="ts">
	import WarningIcon from '@lucide/svelte/icons/triangle-alert';
	import type { Answer, SendQuestion } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import { formatNumber, t } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** What an agent on another computer or in another session wants to send, or what one wants to run in a shell. */
		question: SendQuestion;
		/** Whether it is a command for a shell. */
		command?: boolean;
		/** The other computer that the terminal is on, if it is not this one. */
		computer?: string;
		confirmId: string;
		busy: boolean;
		onanswer: (answer: Answer) => void;
	}

	let { question, command = false, computer, confirmId, busy, onanswer }: Props = $props();

	const uid = $props.id();
	/** The name of the bot that asks, from an address such as bot:reviewer/abc. No project can have a name with a colon. */
	const bot = $derived(/^bot:([^/]+)\//.exec(question.from)?.[1]);
	const text = $derived(question.text);
	const lines = $derived(text.split('\n').length);

	let shown = $state<HTMLElement>();
	let height = $state(0);
	let visible = $state(0);

	// Typing in the terminal makes it another question, and the user has to check the input again.
	const id = $derived(confirmId);
	let empty = $derived.by(() => {
		void id;
		return false;
	});

	// Another text can take the place of the one that the user is about to send. Then the click must not
	// count.
	const LOOK_FIRST = 1000;
	let looked = $state(false);
	$effect(() => {
		void text;
		looked = false;
		const timer = setTimeout(() => (looked = true), LOOK_FIRST);
		return () => clearTimeout(timer);
	});

	const send = () => onanswer({ ok: true, shown: !!shown?.clientHeight && shown.textContent === text, empty: question.leftover && empty });
</script>

<!-- The terminal keeps some room, because the user may have to clear its input. -->
<div class="flex max-h-3/5 min-h-0 shrink-0 flex-col gap-1.5 overflow-y-auto border-b bg-amber-500/10 px-3 py-1.5 text-xs">
	<div class="flex shrink-0 flex-wrap items-center gap-2">
		<p id="{uid}-title" class="min-w-0 flex-1 basis-40 wrap-anywhere" role="status">
			{!command
				? question.agent
					? bot
						? t('Your bot {name} wants to send this message:', { name: bot })
						: t('The agent in {session} wants to send this message:', { session: question.from })
					: t('An agent on {computer} wants to send this:', { computer: question.from })
				: computer === undefined
					? t('An agent wants to run this command:')
					: t('An agent wants to run this command on {computer}:', { computer })}
		</p>
		<div class="ml-auto flex gap-2">
			<Button variant="outline" size="xs" disabled={busy} onclick={() => onanswer({ ok: false, shown: false, empty: false })}>{command ? t("Don't run") : t("Don't send")}</Button>
			<Button size="xs" disabled={busy || !looked || (question.leftover && !empty)} onclick={send}>{command ? t('Run|command') : t('Send')}</Button>
		</div>
	</div>
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div
		class="bg-background focus-visible:ring-ring/50 focus-visible:border-ring overflow-y-auto rounded-md border outline-none focus-visible:ring-2"
		role="region"
		aria-labelledby="{uid}-title"
		tabindex="0"
		style:min-height="min(3.5rem, {height + 2}px)"
		bind:clientHeight={visible}
	>
		<!-- As it is sent: every space takes room, and no characters are joined. -->
		<pre
			class="px-2 py-1.5 font-mono whitespace-break-spaces wrap-anywhere select-text [font-variant-ligatures:none]"
			bind:this={shown}
			bind:offsetHeight={height}>{text}</pre>
	</div>
	<p class="text-muted-foreground shrink-0">
		{#if height > visible}
			<span class="text-foreground font-medium">
				{lines > 1 ? t('Scroll to see all {count} lines.', { count: lines }) : t('Scroll to see all {count} characters.', { count: formatNumber(text.length) })}
			</span>
		{/if}
		{#if command}{t('It runs with your account. What is typed in the shell now is cleared first.')}{:else}{question.leftover ? t('This text is not in the terminal yet.') : t('Only this text is sent. It is not in the terminal yet.')}{/if}
	</p>
	{#if question.long}
		<p class="flex shrink-0 gap-1.5" role="status">
			<WarningIcon class="mt-px size-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
			{t('Agents have answered each other several times without you. Send this only if they should go on.')}
		</p>
	{/if}
	{#if question.leftover}
		<div class="grid shrink-0 gap-1.5">
			<p class="flex gap-1.5" role="status">
				<WarningIcon class="mt-px size-3.5 shrink-0 text-amber-600 dark:text-amber-400" />
				{t('Something else was typed in this terminal. It would be sent as well, so clear it first.')}
			</p>
			<div class="flex items-center gap-2 pb-0.5">
				<Checkbox id="{uid}-empty" class="bg-background" bind:checked={empty} />
				<Label for="{uid}-empty" class="text-xs font-normal">{t('The input of the terminal is empty')}</Label>
			</div>
		</div>
	{/if}
</div>
