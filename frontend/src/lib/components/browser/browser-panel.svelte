<script lang="ts">
	import BackIcon from '@lucide/svelte/icons/arrow-left';
	import ForwardIcon from '@lucide/svelte/icons/arrow-right';
	import WindowIcon from '@lucide/svelte/icons/external-link';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import ReloadIcon from '@lucide/svelte/icons/rotate-cw';
	import StopIcon from '@lucide/svelte/icons/square';
	import XIcon from '@lucide/svelte/icons/x';
	import { tick, untrack } from 'svelte';
	import { BrowserService, BrowserKind as Kind } from '#lib/infra/backend.ts';
	import type { Profile, Computer } from '#lib/domain/types.ts';
	import { browserPanel as panel } from '#lib/state/browser-panel.svelte.ts';
	import { buttonBit, buttonName, draggedWith, heldKey, isWebAddress, keyAction, modifiersOf, picturePoint, shownAddress, wheelPixels } from '#lib/domain/browser-panel.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** The computer of the project on display, if it is another one. */
		computer?: Computer;
		/** Something else of the page is over the panel. */
		covered?: boolean;
		onclose: () => void;
	}

	let { computer, covered = false, onclose }: Props = $props();

	const uid = $props.id();

	let section = $state<HTMLElement>();
	let canvas = $state<HTMLCanvasElement>();
	/** What takes the keys of the page, and what an input method writes into. */
	let keyboard = $state<HTMLTextAreaElement | null>(null);
	let address = $state<HTMLInputElement | null>(null);
	let dialogBox = $state<HTMLElement>();

	/** Not set until they have been read, or if they cannot be. */
	let profiles = $state.raw<Profile[]>();
	let profilesError = $state('');
	/** The name of the profile to make, if there is none yet. */
	let name = $state(t('Preview'));
	let busy = $state(false);

	const items = $derived(
		profiles?.map((p) => ({ value: p.id, label: p.kind === Kind.ForAgents ? t('{name} (for agents)', { name: p.name }) : p.name })) ?? []
	);
	const page = $derived(panel.state);
	const tabs = $derived(page?.tabs ?? []);
	const tab = $derived(tabs.find((one) => one.id === page?.tab));
	const dialog = $derived(page?.dialog);
	const shown = $derived(shownAddress(tab?.address));

	const label = (of: { title: string; address: string }) => of.title || shownAddress(of.address) || t('New tab');

	async function loadProfiles() {
		try {
			const list = (await BrowserService.Profiles()) ?? [];
			profiles = list;
			if (!list.some((p) => p.id === panel.profile)) {
				if (list.length) panel.show(list[0].id);
			} else if (!page && !panel.closed) {
				panel.load();
			}
		} catch (e) {
			profilesError = errorText(e);
		}
	}

	$effect(() => {
		untrack(() => void loadProfiles());
	});

	async function createProfile(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		profilesError = '';
		try {
			const made = await BrowserService.Create(name);
			profiles = [made];
			panel.show(made.id);
		} catch (err) {
			profilesError = errorText(err);
		} finally {
			busy = false;
		}
	}

	/** Opens what is shown in a window of the browser, for what a picture of a page cannot do. */
	async function openInWindow() {
		const at = tab?.address ?? '';
		panel.notice = '';
		try {
			if (isWebAddress(at)) await BrowserService.Open(panel.profile, at);
			else await BrowserService.OpenProfile(panel.profile);
		} catch (e) {
			panel.notice = errorText(e);
		}
	}

	$effect(() => {
		if (canvas) return untrack(() => panel.attach(canvas!));
	});
	$effect(() => {
		const seen = !covered;
		if (canvas) untrack(() => panel.seen(seen));
	});

	/** The browser is told the size of the space, not for each step while it is dragged. */
	function measure(element: HTMLElement) {
		let timer: ReturnType<typeof setTimeout> | undefined;
		let first = true;
		const observer = new ResizeObserver(([entry]) => {
			const { width, height } = entry.contentRect;
			clearTimeout(timer);
			if (first && width && height) {
				first = false;
				panel.resize(width, height);
			} else {
				timer = setTimeout(() => panel.resize(width, height), 150);
			}
		});
		observer.observe(element);
		return () => {
			clearTimeout(timer);
			observer.disconnect();
		};
	}

	// The address.

	/** What the user has typed in the address field, if it is not the address of the page. */
	let typed = $state<string>();
	let editing = false;
	/** A click that focuses the field selects all of it, which WebKit would undo when the button goes up. */
	let focusing = false;

	// The address field follows the page, unless the user is typing in it.
	$effect(() => {
		void shown;
		void page?.tab;
		if (!editing) typed = undefined;
	});

	function go(e: SubmitEvent) {
		e.preventDefault();
		const to = (typed ?? shown).trim();
		if (!to) return;
		editing = false;
		panel.notice = '';
		panel.navigate(to);
	}

	const history = (type: 'back' | 'forward', can?: boolean) => can && panel.send({ type });

	function closeTab(id: string) {
		panel.send({ type: 'closeTab', tab: id });
		// The button goes away with the tab.
		keyboard?.focus({ preventScroll: true });
	}

	// The keyboard of the page.

	/** The keys that the page has been told are down, so that it is told that they are up again. */
	const down = new Map<string, Record<string, unknown>>();
	let composing = false;

	const keyMessage = (e: KeyboardEvent) => ({
		type: 'key',
		key: e.key,
		code: e.code,
		keyCode: e.keyCode,
		location: e.location,
		repeat: e.repeat,
		modifiers: modifiersOf(e)
	});

	function onkeydown(e: KeyboardEvent) {
		// The keys are those of the page, also the shortcuts of the app such as Ctrl+B.
		e.stopPropagation();
		const action = keyAction(e);
		// Without preventDefault, the input method gets the key, and the paste event follows.
		if (action === 'compose' || action === 'paste') return;
		e.preventDefault();
		if (action === 'leave') {
			address?.focus();
			address?.select();
			return;
		}
		if (action === 'copy' || action === 'cut') panel.send({ type: 'copy' });
		if (action === 'copy') return;
		const message = keyMessage(e);
		down.set(heldKey(e), message);
		panel.send({ ...message, event: 'down' });
	}

	function onkeyup(e: KeyboardEvent) {
		e.stopPropagation();
		e.preventDefault();
		if (!down.delete(heldKey(e))) return;
		panel.send({ ...keyMessage(e), event: 'up' });
	}

	function releaseKeys() {
		for (const message of down.values()) panel.send({ ...message, event: 'up', repeat: false, modifiers: 0 });
		down.clear();
		composing = false;
		if (keyboard) keyboard.value = '';
	}

	/** Gives the page the text that an input method or a dead key has put into the field. */
	function commit() {
		if (composing || !keyboard?.value) return;
		const text = keyboard.value;
		keyboard.value = '';
		panel.paste(text);
	}

	function onpaste(e: ClipboardEvent) {
		e.preventDefault();
		panel.paste(e.clipboardData?.getData('text/plain') ?? '');
	}

	/** A menu of the system can copy without a key. */
	function oncopy(e: ClipboardEvent) {
		e.preventDefault();
		panel.send({ type: 'copy' });
	}

	// The mouse of the page.

	/** The buttons that are held, as MouseEvent.buttons: WebKitGTK does not give them for every move. */
	let held = 0;
	let dragging: AbortController | undefined;

	function mouse(e: MouseEvent, event: string, button: string, more: Record<string, number> = {}) {
		if (!canvas) return;
		const at = picturePoint(e, canvas.getBoundingClientRect(), canvas);
		panel.send({ type: 'mouse', event, ...at, button, buttons: held, modifiers: modifiersOf(e), ...more });
	}

	function onmousedown(e: MouseEvent) {
		// Keeps the focus and the selection of the app as they are, and the middle button from pasting.
		e.preventDefault();
		if (keyboard) {
			// An input method shows its choices where the field is.
			const box = keyboard.parentElement!.getBoundingClientRect();
			keyboard.style.left = `${e.clientX - box.left}px`;
			keyboard.style.top = `${e.clientY - box.top}px`;
			keyboard.focus({ preventScroll: true });
		}
		held |= buttonBit(e.button);
		mouse(e, 'down', buttonName(e.button), { clicks: e.detail });
		if (dragging) return;
		// A drag goes on outside of the picture.
		dragging = new AbortController();
		const options = { signal: dragging.signal };
		window.addEventListener('mousemove', (move) => mouse(move, 'move', draggedWith(held)), options);
		window.addEventListener(
			'mouseup',
			(up) => {
				up.preventDefault();
				held &= ~buttonBit(up.button);
				mouse(up, 'up', buttonName(up.button), { clicks: up.detail });
				if (!held) stopDrag();
			},
			options
		);
		window.addEventListener('blur', stopDrag, options);
	}

	function stopDrag() {
		held = 0;
		dragging?.abort();
		dragging = undefined;
	}

	/** Not as an attribute, because the page must not scroll with it. */
	function wheel(element: HTMLElement) {
		const turn = (e: WheelEvent) => {
			e.preventDefault();
			const height = canvas?.height ?? 0;
			mouse(e, 'wheel', 'none', { dx: wheelPixels(e.deltaX, e.deltaMode, height), dy: wheelPixels(e.deltaY, e.deltaMode, height) });
		};
		element.addEventListener('wheel', turn, { passive: false });
		return () => element.removeEventListener('wheel', turn);
	}

	$effect(() => () => {
		releaseKeys();
		stopDrag();
	});

	// Dialogs of the page. Its box takes the keyboard from the page, but none of its buttons does, so
	// that what the user was typing does not answer it.
	const asking = $derived(!!dialog);
	$effect(() => {
		if (!asking) return;
		untrack(() => {
			stopDrag();
			const at = document.activeElement;
			if (at === document.body || section?.contains(at)) void tick().then(() => dialogBox?.focus());
		});
	});

	async function answer(accept: boolean) {
		panel.send({ type: 'dialog', accept });
		await tick();
		keyboard?.focus({ preventScroll: true });
	}
</script>

<section
	bind:this={section}
	aria-label={t('Browser preview')}
	class={cn('bg-background flex h-full min-h-0 min-w-0 flex-col', panel.maximized && 'absolute inset-0 z-30')}
>
	<header class="bg-card flex h-9 shrink-0 items-center gap-1 border-b px-1">
		<h3 class="sr-only">{t('Browser')}</h3>
		{#if profiles?.length}
			<Select.Root type="single" {items} value={panel.profile} onValueChange={(id) => panel.show(id)}>
				<Select.Trigger size="sm" class="max-w-48 min-w-0 text-xs" aria-label={t('Browser profile')}>
					<Select.Value />
				</Select.Trigger>
				<Select.Content>
					{#each items as item (item.value)}
						<Select.Item {...item} />
					{/each}
				</Select.Content>
			</Select.Root>
		{/if}
		<div class="ml-auto"></div>
		<Button
			variant="ghost"
			size="xs"
			aria-label={t('Open in window')}
			aria-disabled={!panel.profile}
			title={t('Open this page in a window of the browser, for what the panel cannot show. What is not saved in the page is lost.')}
			onclick={() => panel.profile && openInWindow()}
		>
			<WindowIcon /> <span class="truncate">{t('Open in window')}</span>
		</Button>
		<Button
			variant="ghost"
			size="icon-xs"
			aria-label={panel.maximized ? t('Restore browser panel') : t('Maximize browser panel')}
			title={panel.maximized ? t('Back to the terminals') : t('Maximize')}
			onclick={() => (panel.maximized = !panel.maximized)}
		>
			{#if panel.maximized}<MinimizeIcon />{:else}<MaximizeIcon />{/if}
		</Button>
		<Button variant="ghost" size="icon-xs" aria-label={t('Close browser panel')} title={t('Close browser panel')} onclick={onclose}><XIcon /></Button>
	</header>

	<div class="flex h-9 shrink-0 items-center gap-0.5 border-b px-1">
		<!-- Not disabled, which would take the keyboard away when the page changes. -->
		<Button
			variant="ghost"
			size="icon-xs"
			class="aria-disabled:opacity-50"
			aria-label={t('Back')}
			title={t('Back')}
			aria-disabled={!page?.canBack}
			onclick={() => history('back', page?.canBack)}><BackIcon /></Button
		>
		<Button
			variant="ghost"
			size="icon-xs"
			class="aria-disabled:opacity-50"
			aria-label={t('Forward')}
			title={t('Forward')}
			aria-disabled={!page?.canForward}
			onclick={() => history('forward', page?.canForward)}><ForwardIcon /></Button
		>
		<Button
			variant="ghost"
			size="icon-xs"
			class="aria-disabled:opacity-50"
			aria-label={page?.loading ? t('Stop loading') : t('Reload')}
			title={page?.loading ? t('Stop loading') : t('Reload')}
			aria-disabled={!page}
			onclick={() => panel.send({ type: page?.loading ? 'stop' : 'reload' })}
		>
			{#if page?.loading}<StopIcon />{:else}<ReloadIcon />{/if}
		</Button>
		<form class="min-w-0 flex-1" onsubmit={go}>
			<Input
				bind:ref={address}
				bind:value={() => typed ?? shown, (v) => (typed = v)}
				class="h-7 text-xs"
				aria-label={t('Address')}
				inputmode="url"
				spellcheck="false"
				autocomplete="off"
				autocapitalize="off"
				placeholder="http://localhost:5173"
				oninput={() => (editing = true)}
				onfocus={(e) => e.currentTarget.select()}
				onmousedown={(e) => (focusing = document.activeElement !== e.currentTarget)}
				onmouseup={(e) => {
					if (focusing) e.preventDefault();
					focusing = false;
				}}
				onblur={() => {
					editing = false;
					if (page) typed = undefined;
				}}
			/>
		</form>
	</div>

	{#if tabs.length > 1}
		<ul class="flex shrink-0 gap-1 overflow-x-auto border-b px-1 py-0.5" aria-label={t('Tabs of the browser')}>
			{#each tabs as one (one.id)}
				<li class={cn('flex shrink-0 items-center rounded-md border', one.id === page?.tab ? 'bg-accent' : 'border-transparent')}>
					<Button
						variant="ghost"
						size="xs"
						class="max-w-40"
						aria-current={one.id === page?.tab ? 'page' : undefined}
						title={label(one)}
						onclick={() => panel.send({ type: 'tab', tab: one.id })}
					>
						<span class="truncate">{label(one)}</span>
					</Button>
					<Button variant="ghost" size="icon-xs" aria-label={t('Close tab {name}', { name: label(one) })} title={t('Close tab')} onclick={() => closeTab(one.id)}><XIcon /></Button>
				</li>
			{/each}
		</ul>
	{/if}

	{#if page?.shared || page?.agent}
		<p class="shrink-0 border-b border-blue-500/50 bg-blue-500/10 px-2 py-1 text-xs wrap-anywhere" role="status">
			{page.agent ? t('{agent} is using this browser.', { agent: page.agent }) : t('Agents have used this browser.')}
			{t('They can see this page and what you type in it.')}
		</p>
	{/if}

	<div class="bg-muted/40 relative min-h-0 flex-1 overflow-hidden" {@attach measure}>
		<!-- A picture of the web page. Its keys are taken by the field below. -->
		<!-- svelte-ignore a11y_no_interactive_element_to_noninteractive_role -->
		<canvas
			bind:this={canvas}
			class={cn('block max-h-full max-w-full', !(panel.drawn && page) && 'invisible')}
			role="img"
			aria-label={tab ? t('Picture of the web page {name}', { name: label(tab) }) : t('Picture of the web page')}
			{onmousedown}
			onmousemove={(e) => !held && mouse(e, 'move', 'none')}
			oncontextmenu={(e) => e.preventDefault()}
			inert={asking}
			{@attach wheel}
		></canvas>
		{#if page}
			<textarea
				bind:this={keyboard}
				class="peer pointer-events-none absolute top-0 left-0 h-4 w-px resize-none overflow-hidden opacity-0"
				aria-label={t('Keyboard of the web page. Keys, also Tab, go to the page. Press F6 to leave.')}
				aria-describedby="{uid}-hint"
				spellcheck="false"
				autocomplete="off"
				autocapitalize="off"
				inert={asking}
				{onkeydown}
				{onkeyup}
				{onpaste}
				{oncopy}
				oncut={oncopy}
				oncompositionstart={() => (composing = true)}
				oncompositionend={() => {
					composing = false;
					commit();
				}}
				oninput={commit}
				onblur={releaseKeys}></textarea>
			<!-- Over the picture, to show that the keys go to the page. -->
			<div class="pointer-events-none absolute inset-0 hidden border-2 border-blue-500 peer-focus:block" aria-hidden="true"></div>
		{/if}

		{#if dialog}
			<div class="bg-background/80 absolute inset-0 flex items-center justify-center p-3">
				<div
					bind:this={dialogBox}
					role="alertdialog"
					tabindex="-1"
					aria-labelledby="{uid}-dialog-title"
					aria-describedby="{uid}-dialog-text"
					class="bg-popover flex max-h-full w-full max-w-sm flex-col gap-2 rounded-md border p-3 text-sm shadow-md"
				>
					<p id="{uid}-dialog-title" class="font-medium">
						{dialog.kind === 'beforeunload' ? t('The web page asks before you leave it') : t('The web page says')}
					</p>
					<div id="{uid}-dialog-text" class="min-h-0 overflow-y-auto wrap-anywhere whitespace-pre-wrap">{dialog.message}</div>
					{#if dialog.kind === 'prompt'}
						<p class="text-muted-foreground text-xs">{t('The panel cannot type an answer to this. Use Open in window for that.')}</p>
					{/if}
					<div class="flex shrink-0 justify-end gap-2">
						{#if dialog.kind !== 'alert'}
							<Button variant="outline" size="sm" onclick={() => answer(false)}>{dialog.kind === 'beforeunload' ? t('Stay') : t('Cancel')}</Button>
						{/if}
						<Button size="sm" onclick={() => answer(true)}>{dialog.kind === 'beforeunload' ? t('Leave') : 'OK'}</Button>
					</div>
				</div>
			</div>
		{:else if profilesError && !profiles}
			<p class="text-destructive absolute inset-0 overflow-y-auto p-3 text-sm wrap-anywhere" role="alert">{profilesError}</p>
		{:else if profiles && !profiles.length}
			<form class="absolute inset-0 flex flex-col items-start gap-2 overflow-y-auto p-3 text-sm" onsubmit={createProfile}>
				<label for="{uid}-name">{t('Name of your first browser profile')}</label>
				<Input id="{uid}-name" bind:value={name} spellcheck="false" autocomplete="off" class="max-w-60" />
				<p class="text-muted-foreground">
					{t('A profile keeps its own logins. To see what agents do, choose a profile for agents, made in Settings > Browser.')}
				</p>
				{#if profilesError}<p class="text-destructive wrap-anywhere" role="alert">{profilesError}</p>{/if}
				<Button type="submit" size="sm" aria-disabled={busy}>{t('Create profile')}</Button>
			</form>
		{:else if panel.closed}
			<div class="absolute inset-0 flex flex-col items-center justify-center gap-2 overflow-y-auto p-3 text-center text-sm">
				<p class="wrap-anywhere" role="status">{panel.closed}</p>
				<Button variant="outline" size="sm" onclick={() => panel.load()}>{t('Show it here again')}</Button>
			</div>
		{:else if !(panel.drawn && page) || page.background || !page.tab}
			<p class="text-muted-foreground pointer-events-none absolute inset-x-0 top-0 bg-inherit p-3 text-center text-sm" role="status">
				{page?.background ? t('The browser does not draw this tab, because another one is in front.') : t('Waiting for the browser…')}
			</p>
		{/if}

		{#if panel.notice}
			<div class="bg-popover absolute inset-x-1 bottom-1 flex items-start gap-2 rounded-md border py-1 pr-1 pl-2 text-xs shadow-md" role="alert">
				<p class="max-h-24 min-w-0 flex-1 overflow-y-auto py-0.5 wrap-anywhere">{panel.notice}</p>
				<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss notice')} title={t('Dismiss')} onclick={() => (panel.notice = '')}><XIcon /></Button>
			</div>
		{/if}
	</div>

	<p id="{uid}-hint" class="text-muted-foreground shrink-0 border-t px-2 py-0.5 text-[0.7rem] leading-tight">
		{t('F6 or Ctrl+L takes the keyboard out of the page. Lists, file and date pickers need Open in window.')}
		{#if computer}{t('Here, localhost is this computer and not {computer}.', { computer: computer.name })}{/if}
	</p>
</section>
