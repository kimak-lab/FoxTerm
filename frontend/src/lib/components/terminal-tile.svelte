<script lang="ts">
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import GripIcon from '@lucide/svelte/icons/grip-vertical';
	import FitIcon from '@lucide/svelte/icons/scaling';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import XIcon from '@lucide/svelte/icons/x';
	import { SessionService } from '../../../bindings/foxterm';
	import type { Answer } from '../../../bindings/foxterm/internal/session';
	import { browserUses } from '#lib/browser-uses.svelte.ts';
	import KindIcon from '#lib/components/kind-icon.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import type { Side } from '#lib/layout.ts';
	import { agentLabel, Connection, errorText, Kind, needsYou, projects, Status, statusColor, statusLabel, type Info } from '#lib/projects.svelte.ts';
	import { focusTerminal, setControlled, setQuestion, showTerminal, takeControl } from '#lib/terminal.ts';
	import { cn } from '#lib/utils.js';
	import SendQuestion from './send-question.svelte';

	interface Props {
		terminal: Info;
		onclose: () => void;
		/** Starts dragging the tile. Absent while the tile is maximized. */
		ongrab?: (e: PointerEvent) => void;
		/** Swaps places with the previous or next tile. */
		onstep?: (step: -1 | 1) => void;
		dragging?: boolean;
		dropSide?: Side;
	}

	let { terminal: t, onclose, ongrab, onstep, dragging = false, dropSide }: Props = $props();

	let error = $state('');
	let opening = $state(false);
	let confirming = $state(false);
	/** The terminal whose missing browser the user has seen. */
	let dismissed = $state('');

	// Read separately, so that a status change does not remount the terminal.
	const id = $derived(t.id);
	const kind = $derived(t.kind);
	$effect(() => setControlled(id, t.controller !== ''));
	// The text of an agent on another computer is not in the terminal, so Enter there does not send it.
	$effect(() => setQuestion(id, t.question ? '' : t.confirmId));
	const offline = $derived((projects.computerOf(id)?.status ?? Connection.Online) !== Connection.Online);
	const active = $derived(projects.current?.name === t.name);
	const maximized = $derived(projects.maximized?.name === t.name);
	const openLabel = $derived(t.resumable ? 'Continue conversation' : 'Reopen');
	const dropArea: Record<Side, string> = {
		left: 'inset-y-0 left-0 w-1/2',
		right: 'inset-y-0 right-0 w-1/2',
		top: 'inset-x-0 top-0 h-1/2',
		bottom: 'inset-x-0 bottom-0 h-1/2'
	};

	async function open() {
		opening = true;
		error = '';
		try {
			const next = await SessionService.Open(t.id);
			projects.select(next);
			focusTerminal(next.id);
		} catch (e) {
			error = errorText(e);
		} finally {
			opening = false;
		}
	}

	/** Answers an agent that asks to press Enter, or to send a text. */
	async function answer(a: Answer) {
		confirming = true;
		error = '';
		try {
			await SessionService.Answer(t.id, t.confirmId, a);
			focusTerminal(t.id);
		} catch (e) {
			error = errorText(e);
		} finally {
			confirming = false;
		}
	}

	async function fit() {
		error = '';
		try {
			await takeControl(t.id);
			focusTerminal(t.id);
		} catch (e) {
			error = errorText(e);
		}
	}

	function step(e: KeyboardEvent) {
		if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') onstep?.(-1);
		else if (e.key === 'ArrowRight' || e.key === 'ArrowDown') onstep?.(1);
		else return;
		e.preventDefault();
	}
</script>

<section
	data-tile={t.name}
	aria-label="Terminal {t.name}"
	class={cn(
		'bg-background relative flex h-full min-h-0 flex-col overflow-hidden rounded-lg border',
		active && 'border-ring',
		needsYou(t) && 'border-amber-500/70',
		dragging && 'opacity-40'
	)}
	onfocusin={() => projects.select(t)}
>
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<header
		class={cn('bg-card flex h-8 shrink-0 items-center gap-1.5 border-b pr-1 pl-1 text-xs select-none', ongrab && 'cursor-grab touch-none')}
		onpointerdown={(e) => {
			if ((e.target as Element).closest('[data-action]')) return;
			ongrab?.(e);
		}}
		ondblclick={(e) => {
			if (!(e.target as Element).closest('[data-action]')) projects.toggleMaximized(t);
		}}
	>
		{#if ongrab}
			<Button
				variant="ghost"
				size="icon-xs"
				class="text-muted-foreground cursor-grab"
				aria-label="Move {t.name}"
				title="Drag to move, or press the arrow keys"
				data-grip={t.name}
				onkeydown={step}><GripIcon /></Button
			>
		{/if}
		<KindIcon kind={t.kind} named class="text-muted-foreground size-3.5 shrink-0" />
		<h2 class="truncate font-medium">{t.name}</h2>
		{#if t.origin}
			{const origin = $derived(`opened by an agent on ${t.origin?.name}`)}
			<span class="text-muted-foreground min-w-0 shrink-[999] truncate" title={origin}>· {origin}</span>
		{/if}
		{#if browserUses.of(t.id)}
			<span class="shrink-0 text-blue-600 dark:text-blue-400" title="Using the browser">
				<BrowserInUseIcon class="size-3.5" /><span class="sr-only">Using the browser</span>
			</span>
		{/if}
		<span class={cn('ml-auto shrink-0', statusColor(t))}>{statusLabel[t.status]}</span>
		<div data-action class="flex shrink-0">
			{#if t.controller && !offline}
				<Button
					variant="ghost"
					size="icon-xs"
					aria-label="Fit {t.name} to this window"
					title="Another computer decides on the size. Fit it to this window"
					onclick={fit}
				>
					<FitIcon />
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="icon-xs"
				aria-label={maximized ? `Restore ${t.name} to the grid` : `Maximize ${t.name}`}
				title={maximized ? 'Back to grid' : 'Maximize'}
				onclick={() => projects.toggleMaximized(t)}
			>
				{#if maximized}<MinimizeIcon />{:else}<MaximizeIcon />{/if}
			</Button>
			<Button variant="ghost" size="icon-xs" aria-label="Close {t.name}" title="Close terminal" onclick={onclose}><XIcon /></Button>
		</div>
	</header>

	{#if error || t.error}
		<p class="text-destructive bg-destructive/10 border-b px-3 py-1.5 text-xs wrap-anywhere" role="alert">{error || t.error}</p>
	{/if}
	{#if t.browserError && t.status !== Status.Ended && dismissed !== t.id}
		<div class="flex items-center gap-2 border-b bg-amber-500/10 py-1 pr-1 pl-3 text-xs" role="status">
			<p class="min-w-0 flex-1 wrap-anywhere">No browser for this agent{projects.on(t.id)}: {t.browserError}</p>
			<Button variant="ghost" size="icon-xs" aria-label="Dismiss the message about the browser" title="Dismiss" onclick={() => (dismissed = t.id)}>
				<XIcon />
			</Button>
		</div>
	{/if}
	{#if t.question}
		<SendQuestion question={t.question} confirmId={t.confirmId} busy={confirming} onanswer={answer} />
	{:else if t.status === Status.Confirm}
		<div class="flex flex-wrap items-center gap-2 border-b bg-amber-500/10 px-3 py-1.5 text-xs" role="status">
			<p class="min-w-0 flex-1">An agent{projects.on(t.id)} wants to press Enter here. Check what is typed or selected in the terminal.</p>
			<Button variant="outline" size="xs" disabled={confirming} onclick={() => answer({ ok: false, shown: false, empty: false })}>Don't send</Button>
			<Button size="xs" disabled={confirming} onclick={() => answer({ ok: true, shown: false, empty: false })}>Send</Button>
		</div>
	{:else if needsYou(t)}
		<p class="border-b bg-amber-500/10 px-3 py-1.5 text-xs wrap-anywhere" role="status">
			{agentLabel(t)} {t.status === Status.Permission && t.waiting?.length ? 'is waiting for your permission' : 'is waiting for your answer'}{#if t.status === Status.Permission && t.waiting?.length}:
				<code class="font-mono">{t.waiting.join(' · ')}</code>{/if}
		</p>
	{:else if t.status === Status.Ended}
		<div class="bg-muted/50 flex items-center gap-3 border-b px-3 py-1 text-xs" role="status">
			{t.kind === Kind.Shell ? 'Shell ended.' : 'Session ended.'}
			<Button variant="outline" size="xs" disabled={opening} onclick={open}>{openLabel}</Button>
		</div>
	{/if}

	{#if t.status === Status.Saved}
		<Empty.Root class="min-h-0 gap-3 p-3">
			<Empty.Header>
				<Empty.Description>
					{#if t.kind === Kind.Shell}
						The shell starts fresh in the same folder.
					{:else if t.resumable}
						The last conversation can be continued.
					{:else}
						There is no conversation yet, so {agentLabel(t)} starts fresh.
					{/if}
				</Empty.Description>
			</Empty.Header>
			<Button size="sm" disabled={opening} onclick={open}>{openLabel}</Button>
		</Empty.Root>
	{:else}
		{#key id}
			<div class="min-h-0 flex-1 overflow-hidden py-1 pl-2" {@attach (node) => showTerminal(node, id, kind)}></div>
		{/key}
	{/if}

	{#if dropSide}
		<div class={cn('bg-primary/20 border-primary pointer-events-none absolute z-10 rounded-lg border-2', dropArea[dropSide])}></div>
	{/if}
</section>
