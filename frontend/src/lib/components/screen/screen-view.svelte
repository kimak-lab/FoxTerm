<script lang="ts">
	import ClipboardIcon from '@lucide/svelte/icons/clipboard-x';
	import FitIcon from '@lucide/svelte/icons/scan';
	import KeyboardIcon from '@lucide/svelte/icons/keyboard';
	import LockIcon from '@lucide/svelte/icons/lock';
	import PointerIcon from '@lucide/svelte/icons/mouse-pointer-2';
	import { untrack } from 'svelte';
	import { buttonBit, heldKey, wheelPixels } from '#lib/domain/browser-panel.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { BADGE_COLORS, colorOf, type Someone } from '#lib/domain/people.ts';
	import { RemoteScreen } from '#lib/state/screen.svelte.ts';
	import { clipboardProblem, controlText, drawnSize, LEAVE_KEYS, leavesScreen, moveText, notches, partOf, pressAll, remoteKey, SHORTCUTS, type ScreenViewer } from '#lib/domain/screen.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { cn } from '#lib/utils.js';
	import PersonBadge from '#lib/components/common/person-badge.svelte';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	const screen = new RemoteScreen();

	let canvas = $state<HTMLCanvasElement>();
	let surface = $state<HTMLElement>();
	let controlButton = $state<HTMLButtonElement | null>(null);
	let space = $state.raw({ width: 0, height: 0 });
	let ratio = $state(window.devicePixelRatio);
	let fit = $state(true);
	let keysOpen = $state(false);
	/** The screen has the keyboard, or gets it back together with the window. */
	let active = $state(false);

	const info = $derived(screen.info);
	const others = $derived(info?.viewers.filter((v) => !v.you) ?? []);
	const drawn = $derived(drawnSize(screen.size, space, fit, ratio));
	const shown = $derived(drawn.width > 0);
	const name = $derived(screen.news?.name ?? t('the other computer'));
	const label = (v: ScreenViewer) => v.person.name || v.device;
	const someone = (v: ScreenViewer) => ({ id: v.id, person: v.person, device: v.device, you: v.you }) as Someone;
	const noClipboard = $derived(info && screen.controlling ? clipboardProblem(info, name) : '');
	const problem = $derived(screen.failed || tm((screen.news?.status !== 'on' ? screen.news?.message : '') || ''));
	const waiting = $derived(
		!screen.news || screen.news.status === 'connecting' ? t('Connecting to {name}…', { name }) : t('Waiting for the first picture…')
	);

	$effect(() => settings.connect());
	$effect(() => {
		if (canvas) return untrack(() => screen.connect(canvas!));
	});
	$effect(() => {
		// Another monitor or zoom.
		const change = () => (ratio = window.devicePixelRatio);
		window.addEventListener('resize', change);
		return () => window.removeEventListener('resize', change);
	});

	function measure(element: HTMLElement) {
		const observer = new ResizeObserver(([entry]) => (space = { width: entry.contentRect.width, height: entry.contentRect.height }));
		observer.observe(element);
		return () => observer.disconnect();
	}

	/** What is pressed on the other computer because of this window. */
	const keys = new Set<string>();
	let held = 0;
	let dragging: AbortController | undefined;

	function letGo() {
		held = 0;
		dragging?.abort();
		dragging = undefined;
		keys.clear();
	}

	/** Another window has the keyboard now, so this one would not see that a key goes up. */
	function release() {
		letGo();
		screen.input({ kind: 'release' });
	}

	$effect(() => {
		// The host lets go of everything when control changes.
		void screen.controlling;
		untrack(letGo);
	});

	/**
	 * Not whether the window has the keyboard: the desktop asks the user in a window of its own whether this one gets
	 * all keys, and must not lose the question because of that.
	 */
	const look = () => setTimeout(() => (active = !!surface && document.activeElement === surface));

	$effect(() => {
		const wanted = screen.controlling && active;
		untrack(() => screen.takeKeys(wanted));
	});
	$effect(() => {
		// The key that did it goes up without this window.
		if (screen.lostKeys) untrack(release);
	});

	function take(control: boolean) {
		screen.control(control);
		if (control) surface?.focus({ preventScroll: true });
	}

	function send(shortcut: string[]) {
		keysOpen = false;
		screen.input(...pressAll(shortcut));
	}

	function onkeydown(e: KeyboardEvent) {
		if (!screen.controlling) return;
		e.preventDefault();
		e.stopPropagation();
		if (leavesScreen(e)) {
			release();
			controlButton?.focus();
			return;
		}
		// The other computer repeats a key that is held by itself.
		const key = remoteKey(e.code, screen.hasKeys);
		if (e.repeat || !key) return;
		keys.add(heldKey(e));
		screen.input({ kind: 'key', key, down: true });
	}

	function onkeyup(e: KeyboardEvent) {
		if (!screen.controlling) return;
		e.preventDefault();
		e.stopPropagation();
		if (keys.delete(heldKey(e))) screen.input({ kind: 'key', key: remoteKey(e.code, true), down: false });
	}

	const place = (e: MouseEvent) => partOf(e, canvas!.getBoundingClientRect());

	function onmousemove(e: MouseEvent) {
		if (dragging || !shown) return;
		if (screen.controlling) screen.input({ kind: 'move', ...place(e) });
		else screen.point(place(e));
	}

	function onmousedown(e: MouseEvent) {
		if (!shown) return;
		e.preventDefault();
		surface?.focus({ preventScroll: true });
		if (!screen.controlling) return;
		screen.takeLostKeys();
		held |= buttonBit(e.button);
		screen.input({ kind: 'move', ...place(e) }, { kind: 'button', button: e.button, down: true });
		if (dragging) return;
		// A drag goes on outside of the picture.
		dragging = new AbortController();
		const { signal } = dragging;
		window.addEventListener('mousemove', (move) => screen.input({ kind: 'move', ...place(move) }), { signal });
		window.addEventListener(
			'mouseup',
			(up) => {
				up.preventDefault();
				held &= ~buttonBit(up.button);
				screen.input({ kind: 'move', ...place(up) }, { kind: 'button', button: up.button, down: false });
				if (held) return;
				dragging?.abort();
				dragging = undefined;
			},
			{ signal }
		);
	}

	/** Not as an attribute, because the window must not scroll with it. */
	function wheel(element: HTMLElement) {
		const turn = (e: WheelEvent) => {
			if (!screen.controlling) return;
			e.preventDefault();
			const turned = (delta: number) => notches(wheelPixels(delta, e.deltaMode, element.clientHeight));
			screen.input({ kind: 'wheel', x: turned(e.deltaX), y: turned(e.deltaY) });
		};
		element.addEventListener('wheel', turn, { passive: false });
		return () => element.removeEventListener('wheel', turn);
	}
</script>

<svelte:window onblur={release} />

<main class="bg-background flex h-svh min-h-0 flex-col">
	<h1 class="sr-only">{t('Screen of {name}', { name })}</h1>
	<header class="bg-card flex h-11 shrink-0 items-center gap-2 border-b px-2 text-xs">
		{#if info}
			<Button
				bind:ref={controlButton}
				size="sm"
				variant={screen.controlling ? 'outline' : 'default'}
				disabled={!info.canControl}
				title={info.canControl
					? screen.controlling
						? t('Every key goes to {name} while the screen has the keyboard. {keys} brings it back here.', { name, keys: LEAVE_KEYS })
						: t('Use the mouse and keyboard of {name}', { name })
					: t('You can only watch this screen. If it is your computer, set up the screen there again, and allow remote interaction in the dialog.')}
				onclick={() => take(!screen.controlling)}
			>
				<PointerIcon />
				{screen.controlling ? t('Release control') : t('Take control')}
			</Button>
			{#if screen.controlling && screen.needsSendKeys}
				<Popover.Root bind:open={keysOpen}>
					<Popover.Trigger>
						{#snippet child({ props })}
							<Button {...props} size="sm" variant="outline" title={t('Shortcuts that this computer would take itself')}><KeyboardIcon /> {t('Send keys')}</Button>
						{/snippet}
					</Popover.Trigger>
					<Popover.Content align="start" class="grid w-48 gap-0.5 p-1" aria-label={t('Send keys to {name}', { name })}>
						{#each SHORTCUTS as s (s.label)}
							<Button variant="ghost" size="sm" class="justify-start" onclick={() => send(s.keys)}>{s.label}</Button>
						{/each}
					</Popover.Content>
				</Popover.Root>
			{/if}
			<p class="text-muted-foreground min-w-0 truncate" role="status">{controlText(info)}</p>
			{#if noClipboard}
				<Popover.Root>
					<Popover.Trigger>
						{#snippet child({ props })}
							<Button {...props} size="sm" variant="ghost" class="text-amber-700 dark:text-amber-400" title={noClipboard}><ClipboardIcon /> {t('No copy and paste')}</Button>
						{/snippet}
					</Popover.Trigger>
					<Popover.Content align="start" class="w-80 p-3 text-sm wrap-anywhere">{noClipboard}</Popover.Content>
				</Popover.Root>
			{/if}
			{#if info.locked}
				<span class="flex shrink-0 items-center gap-1 text-amber-700 dark:text-amber-400" title={t('Take control and type the password to unlock it. It is locked again after you leave.')}>
					<LockIcon class="size-3.5" /> {t('Locked')}
				</span>
			{/if}
		{/if}
		<div class="ml-auto"></div>
		{#if others.length}
			<ul class="flex items-center gap-1" aria-label={t('Others who watch')}>
				{#each others as v (v.id)}
					<li class="flex items-center gap-1">
						<PersonBadge person={someone(v)} />
						<span class="max-w-32 truncate max-lg:sr-only">{label(v)}</span>
					</li>
				{/each}
			</ul>
		{/if}
		{#if screen.delay}
			<span class="text-muted-foreground shrink-0 tabular-nums" title={t('How long a message takes to {name} and back', { name })}>{t('{delay} ms', { delay: screen.delay })}</span>
		{/if}
		{#if shown}
			<Button size="sm" variant="outline" aria-pressed={fit} title={fit ? t('Show the screen in its own size') : t('Show all of the screen')} onclick={() => (fit = !fit)}>
			<FitIcon /> {t('Fit')}
			</Button>
		{/if}
	</header>
	{#if screen.notice}
		<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{tm(screen.notice)}</p>
	{/if}
	{#each screen.moves as m (m.id)}
		{const text = $derived(moveText(m, name))}
		<div class="bg-card flex min-h-9 items-center gap-2 border-b px-3 py-1 text-xs">
			<p class="min-w-0 wrap-anywhere tabular-nums" role={m.asks ? 'alert' : undefined}>{text}</p>
			{#if m.asks}
				<Button size="sm" class="ml-auto" onclick={() => screen.answerMove(m.id, true)}>{t('Copy')}</Button>
			{:else}
				<progress class="h-1.5 min-w-16 flex-1 accent-blue-500" max={m.size || 1} value={m.done} aria-label={t('Files copied')}></progress>
			{/if}
			<Button size="sm" variant="outline" onclick={() => screen.answerMove(m.id, false)}>{t('Cancel')}</Button>
		</div>
	{/each}
	<div class={cn('relative min-h-0 flex-1 bg-neutral-900', fit ? 'overflow-hidden' : 'overflow-auto')} {@attach measure}>
		<!-- All keys and clicks on it belong to the other computer, which has its own names for what is there. -->
		<!-- With control, its mouse is part of the picture and has the right shape, so the one of this computer would be a second one. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
		<div
			bind:this={surface}
			role="application"
			aria-label={t('Screen of {name}', { name })}
			tabindex="0"
			class={cn('relative m-auto outline-none', screen.controlling && 'cursor-none focus-visible:ring-2 focus-visible:ring-blue-500', !shown && 'invisible')}
			style="width: {drawn.width}px; height: {drawn.height}px; top: {Math.max(0, (space.height - drawn.height) / 2)}px"
			{onkeydown}
			{onkeyup}
			{onmousemove}
			{onmousedown}
			onmouseleave={() => !screen.controlling && screen.point()}
			oncontextmenu={(e) => e.preventDefault()}
			onfocus={look}
			onblur={() => {
				release();
				look();
			}}
			{@attach wheel}
		>
			<canvas bind:this={canvas} class="block size-full" aria-hidden="true"></canvas>
			{#each screen.pointers as p (p.id)}
				{const who = $derived(others.find((v) => v.id === p.id))}
				{#if who}
					<div class="pointer-events-none absolute z-10 flex items-start" style="left: {p.x * 100}%; top: {p.y * 100}%" aria-hidden="true">
						<svg viewBox="0 0 12 18" class="h-4.5 w-3 shrink-0 drop-shadow"><path d="M0 0v15l4-4 3 6 2-1-3-6h6z" fill="white" stroke="black" stroke-width=".8" /></svg>
						<span class={cn('mt-3 max-w-40 truncate rounded px-1.5 py-0.5 text-[11px] font-medium text-white', BADGE_COLORS[colorOf(p.id)])}>{label(who)}</span>
					</div>
				{/if}
			{/each}
		</div>
		{#if !shown}
			<div class="absolute inset-0 grid place-content-center justify-items-center gap-3 p-6 text-center text-sm text-neutral-200">
				<p class="max-w-prose wrap-anywhere" role={problem ? 'alert' : 'status'}>{problem || waiting}</p>
				{#if !screen.failed && (screen.news?.status === 'stopped' || screen.news?.status === 'waiting')}
					<Button size="sm" variant="secondary" onclick={() => screen.retry()}>{t('Try again')}</Button>
				{/if}
			</div>
		{/if}
	</div>
</main>
