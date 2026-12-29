<script lang="ts">
	import { createDraggable } from '@dnd-kit/svelte';
	import BrowserInUseIcon from '@lucide/svelte/icons/app-window';
	import EyeIcon from '@lucide/svelte/icons/eye';
	import CommentIcon from '@lucide/svelte/icons/message-square';
	import GripIcon from '@lucide/svelte/icons/grip-vertical';
	import FitIcon from '@lucide/svelte/icons/scaling';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import DraftIcon from '@lucide/svelte/icons/pen-line';
	import BranchIcon from '@lucide/svelte/icons/git-branch';
	import XIcon from '@lucide/svelte/icons/x';
	import { SessionService, Connection, Kind, Status } from '#lib/infra/backend.ts';
	import { on } from '#lib/infra/events.ts';
	import type { Answer, Info } from '#lib/domain/types.ts';
	import { browserUses } from '#lib/state/browser-uses.svelte.ts';
	import { comments } from '#lib/state/comments.svelte.ts';
	import { commentsLabel } from '#lib/domain/comments.ts';
	import { controlChoice, controlText } from '#lib/domain/control.ts';
	import { controls } from '#lib/state/control.svelte.ts';
	import { closeDraft, openDrafts, showDraft } from '#lib/state/drafts.svelte.ts';
	import Comments from '#lib/components/terminal/comments.svelte';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import PersonBadge from '#lib/components/common/person-badge.svelte';
	import SharedDraft from '#lib/components/terminal/shared-draft.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import type { Side } from '#lib/domain/layout.ts';
	import { watchingText } from '#lib/domain/sharing.ts';
	import { atTerminal, nameOf, typingText } from '#lib/domain/people.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { presence } from '#lib/state/presence.svelte.ts';
	import { agentLabel, needsYou, statusColor, statusLabel } from '#lib/state/labels.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { answerControl, askControl, focusTerminal, pasteInto, setControlled, setQuestion, setViewOnly, showTerminal, takeControl } from '#lib/state/terminal.ts';
	import { cn } from '#lib/utils.js';
	import SendQuestion from '#lib/components/terminal/send-question.svelte';

	interface Props {
		terminal: Info;
		onclose: () => void;
		/** Swaps places with the previous or next tile. Absent while the tile is maximized, and then cannot be dragged. */
		onstep?: (step: -1 | 1) => void;
		dragging?: boolean;
		dropSide?: Side;
	}

	let { terminal: t, onclose, onstep, dragging = false, dropSide }: Props = $props();

	const draggable = createDraggable({
		get id() {
			return t.name;
		},
		get disabled() {
			return !onstep;
		}
	});

	let error = $state('');
	let opening = $state(false);
	let confirming = $state(false);
	/** The terminal whose missing browser the user has seen. */
	let dismissed = $state('');

	// Read separately, so that a status change does not remount the terminal.
	const id = $derived(t.id);
	const kind = $derived(t.kind);
	/** Set if the terminal is one of somebody else. If they do not let the user type, it keeps the size that it has there. */
	const owner = $derived(projects.teamOf(id));
	const viewOnly = $derived(!projects.mayType(id));
	$effect(() => setViewOnly(id, viewOnly));
	$effect(() => setControlled(id, viewOnly || t.controller !== ''));
	// The text of an agent on another computer is not in the terminal, so Enter there does not send it.
	$effect(() => setQuestion(id, t.question ? '' : t.confirmId));
	$effect(() =>
		on('files-dropped', ({ data }) => {
			if (data.terminal !== id) return;
			error = data.error;
			if (data.texts) pasteInto(id, data.texts);
		})
	);
	const offline = $derived((projects.computerOf(id)?.status ?? Connection.Online) !== Connection.Online);
	const active = $derived(projects.current?.name === t.name);
	const maximized = $derived(projects.maximized?.name === t.name);
	const openLabel = $derived(t.resumable ? 'Continue conversation' : 'Reopen');
	/** Set while control of the typing concerns the user: another person has it, or asks for the user's. */
	const control = $derived(offline || viewOnly ? undefined : controls.of(t.id));
	const choice = $derived(control && controlChoice(control));
	const news = $derived(controls.news(t.id));
	/** A request about control is on its way. */
	let asking = $state(false);
	/** Others who look at this terminal or type in it. */
	const here = $derived(atTerminal(presence.of(t.id), t.id));
	const typing = $derived(typingText(presence.of(t.id), t.id));
	const drafting = $derived(openDrafts.has(t.id));
	/** The shared draft is for working with others, on sessions of an AI CLI. */
	const draftable = $derived(projects.roleOf(id) !== 'viewer' && t.kind !== Kind.Shell && (drafting || !!owner || presence.hadCompany(t.id)));
	const commenting = $derived(comments.open.has(t.id));
	const unresolved = $derived(comments.of(t.id)?.open ?? 0);
	/** A user who works alone, without comments, sees no button for them. */
	const commentable = $derived(!owner && (commenting || (comments.supported(t.id) && (!!comments.of(t.id) || presence.hadCompany(t.id)))));
	/** Which guests watch it, which they cannot hide. */
	const watched = $derived(watchingText(organizations.watching(t.id)));
	/** On another computer, whoever is not there can read the comment later, so it can always be written. */
	const quotable = $derived(!owner && !commenting && comments.selected(t.id) && comments.supported(t.id) && (commentable || t.id.includes(':')));
	/** How many badges a tile has room for. The rest is counted. */
	const BADGES = 2;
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

	const fit = () => act(() => takeControl(t.id));

	/** Takes control, asks for it, or answers who has asked. Typing goes on in the terminal afterwards. */
	async function act(what: () => Promise<unknown>) {
		asking = true;
		error = '';
		try {
			await what();
			focusTerminal(t.id);
		} catch (e) {
			error = errorText(e);
		} finally {
			asking = false;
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
	{@attach draggable.attach}
	aria-label="Terminal {t.name}"
	class={cn(
		'bg-background relative flex h-full min-h-0 flex-col overflow-hidden rounded-lg border',
		active && 'border-ring',
		needsYou(t) && 'border-amber-500/70',
		dragging && 'opacity-40'
	)}
	onfocusin={() => projects.select(t)}
>
	<!-- A click only moves typing to the terminal, which the keyboard reaches by itself. -->
	<!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
	<header
		class={cn('bg-card @container flex h-8 shrink-0 items-center gap-1.5 border-b pr-1 pl-1 text-xs select-none', onstep && 'cursor-grab touch-none')}
		{@attach draggable.attachHandle}
		onclick={(e) => {
			// Enter on the grip is a click without a count.
			if (!onstep || !e.detail || (e.target as Element).closest('[data-action]')) return;
			projects.select(t);
			focusTerminal(t.id);
		}}
		ondblclick={(e) => {
			if (!(e.target as Element).closest('[data-action]')) projects.toggleMaximized(t);
		}}
	>
		{#if onstep}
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
		{#if t.worktree}
			{const where = $derived(`In a git worktree on branch ${t.worktree?.branch}: ${t.cwd}`)}
			<span class="text-muted-foreground flex min-w-0 shrink-[999] items-center gap-0.5" title={where}>
				<BranchIcon class="size-3 shrink-0" /><span class="truncate" aria-hidden="true">{t.worktree.branch}</span>
				<span class="sr-only">{where}</span>
			</span>
		{/if}
		{#if t.origin}
			{const origin = $derived(`opened by an agent on ${t.origin?.name}`)}
			<span class="text-muted-foreground min-w-0 shrink-[999] truncate" title={origin}>· {origin}</span>
		{/if}
		{#if watched}
			<span class="shrink-0 text-blue-600 dark:text-blue-400" title={watched}><EyeIcon class="size-3.5" /><span class="sr-only">{watched}</span></span>
		{/if}
		{#if browserUses.of(t.id)}
			<span class="shrink-0 text-blue-600 dark:text-blue-400" title="Using the browser">
				<BrowserInUseIcon class="size-3.5" /><span class="sr-only">Using the browser</span>
			</span>
		{/if}
		<!-- Always here, and it takes only the space that is free: who comes and goes, and who types, moves nothing
		else. It is not announced, so that a screen reader does not interrupt for it. -->
		<div class={cn('flex min-w-0 flex-1 items-center justify-end gap-1 overflow-hidden px-0.5', here.length && 'min-w-6')}>
			{#if typing}<span class="text-muted-foreground min-w-0 truncate" aria-hidden="true">{typing}</span>{/if}
			{#if here.length}
				<span class="flex shrink-0 -space-x-1">
					{#each here.slice(0, BADGES) as person, i (person.id)}
						<!-- A narrow tile only has room for the first one, who is the one typing if anyone does. -->
						{const typingHere = $derived(person.typing === t.id)}
						<PersonBadge {person} typing={typingHere} class={cn(typingHere && 'z-1', i && '@max-xs:hidden')} />
					{/each}
				</span>
				{#if here.length > BADGES}<span class="text-muted-foreground shrink-0 @max-xs:hidden" aria-hidden="true">+{here.length - BADGES}</span>{/if}
				<span class="sr-only">{typing ? `${typing}. ` : ''}Here: {here.map(nameOf).join(', ')}</span>
			{/if}
		</div>
		<span class={cn('shrink-0', statusColor(t))}>{statusLabel[t.status]}</span>
		<div data-action class="flex shrink-0">
			{#if commentable}
				<Button
					variant="ghost"
					size={unresolved ? 'xs' : 'icon-xs'}
					aria-label={commentsLabel(t.name, unresolved)}
					aria-pressed={commenting}
					title={commenting ? 'Close the comments' : 'Comments'}
					class={commenting ? 'bg-muted' : ''}
					onclick={() => (commenting ? comments.close(t.id) : comments.show(t))}
				>
					<CommentIcon />
					{#if unresolved}<span aria-hidden="true">{unresolved}</span>{/if}
				</Button>
			{/if}
			{#if draftable}
				<Button
					variant="ghost"
					size="icon-xs"
					aria-label="Shared draft of {t.name}"
					aria-pressed={drafting}
					title={drafting ? 'Close the shared draft' : 'Write a prompt together'}
					class={drafting ? 'bg-muted' : ''}
					onclick={() => (drafting ? closeDraft(t.id) : showDraft(t.id))}
				>
					<DraftIcon />
				</Button>
			{/if}
			<!-- While another person has control, the size is theirs too: only Take control below changes that. -->
			{#if t.controller && !viewOnly && !offline && !(control && !control.yours)}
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
			{#if !viewOnly}
				<Button variant="ghost" size="icon-xs" aria-label="Close {t.name}" title="Close terminal" onclick={onclose}><XIcon /></Button>
			{/if}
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
	{#if owner && viewOnly}
		{#if needsYou(t)}
			<p class="border-b bg-amber-500/10 px-3 py-1.5 text-xs wrap-anywhere" role="status">{agentLabel(t)} is waiting for {owner.person || 'its owner'}</p>
		{:else if t.status === Status.Ended}
			<p class="bg-muted/50 border-b px-3 py-1.5 text-xs" role="status">{t.kind === Kind.Shell ? 'Shell ended.' : 'Session ended.'}</p>
		{/if}
	{:else if t.question}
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

	<div class="relative flex min-h-0 flex-1 flex-col">
		{#if t.status === Status.Saved}
			<Empty.Root class="min-h-0 gap-3 p-3">
				<Empty.Header>
					<Empty.Description>
						{#if viewOnly}
							This terminal is not open there at the moment.
						{:else if t.kind === Kind.Shell}
							The shell starts fresh in the same folder.
						{:else if t.resumable}
							The last conversation can be continued.
						{:else}
							There is no conversation yet, so {agentLabel(t)} starts fresh.
						{/if}
					</Empty.Description>
				</Empty.Header>
				{#if !viewOnly}<Button size="sm" disabled={opening} onclick={open}>{openLabel}</Button>{/if}
			</Empty.Root>
		{:else}
			{#key id}
				<!-- Files can be dropped here. Wails adds the class while they are over it, so nothing here may change the
				classes. What the app does with the files is in dropped.go. -->
				<div
					class="after:bg-primary/20 after:border-primary relative min-h-0 flex-1 overflow-hidden py-1 pl-2 after:pointer-events-none after:absolute after:inset-0 after:z-10 after:hidden after:rounded-b-lg after:border-2 [&.file-drop-target-active]:after:block"
					data-file-drop-target={owner ? undefined : ''}
					data-terminal={id}
					{@attach (node) => showTerminal(node, id, kind)}
				></div>
			{/key}
		{/if}
		{#if drafting && t.kind !== Kind.Shell && projects.roleOf(id) !== 'viewer'}
			{#key id}<SharedDraft terminal={t} {offline} />{/key}
		{/if}
		{#if quotable}
			<Button size="xs" class="absolute top-1 right-3 z-10 shadow-md" aria-label="Comment on the selected text of {t.name}" onclick={() => comments.show(t)}>
				<CommentIcon /> Comment
			</Button>
		{/if}
		{#if commenting}
			{#key id}<Comments terminal={t} {offline} />{/key}
		{/if}
	</div>

	<!-- Always here, so that a screen reader announces what appears in it. -->
	<div class="shrink-0 text-xs" role="status">
		{#if news}
			<div class="bg-muted/50 flex items-center gap-2 border-t py-1 pr-1 pl-3">
				<p class="min-w-0 flex-1 wrap-anywhere">{news}</p>
				<Button variant="ghost" size="icon-xs" aria-label="Dismiss the message about {t.name}" title="Dismiss" onclick={() => controls.dismiss(t.id)}>
					<XIcon />
				</Button>
			</div>
		{/if}
		{#if control}
			<div class="flex flex-wrap items-center gap-2 border-t bg-amber-500/10 px-3 py-1.5">
				<p class="min-w-0 flex-1 wrap-anywhere">{controlText(control)}</p>
				{#if choice === 'answer'}
					{const request = $derived(control.request ?? '')}
					<Button variant="outline" size="xs" disabled={asking} aria-label="Keep control of {t.name}" onclick={() => act(() => answerControl(t.id, request, false))}>
						Keep
					</Button>
					<Button size="xs" disabled={asking} aria-label="Give control of {t.name}" onclick={() => act(() => answerControl(t.id, request, true))}>Give</Button>
				{:else if choice === 'take'}
					<Button size="xs" disabled={asking} aria-label="Take control of {t.name}" onclick={fit}>Take control</Button>
				{:else if choice === 'ask'}
					<Button size="xs" disabled={asking} aria-label="Ask for control of {t.name}" onclick={() => act(() => askControl(t.id))}>Ask for control</Button>
				{/if}
			</div>
		{/if}
	</div>

	{#if dropSide}
		<div class={cn('bg-primary/20 border-primary pointer-events-none absolute z-10 rounded-lg border-2', dropArea[dropSide])}></div>
	{/if}
</section>
