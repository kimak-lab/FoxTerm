<script lang="ts">
	import { onDestroy } from 'svelte';
	import { sidebarWidth } from '#lib/state/sidebar.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	const STEP = 16;

	let handle: HTMLElement;
	/** Where the drag started. */
	let from = { x: 0, width: 0 };

	onDestroy(stop);

	/** The width on screen. It is less than the chosen one in a small window. */
	const shown = () => handle.parentElement!.getBoundingClientRect().width;

	function start(e: PointerEvent) {
		if (e.button !== 0) return;
		// Keeps the focus in the terminal, and does not select text.
		e.preventDefault();
		handle.setPointerCapture(e.pointerId);
		from = { x: e.clientX, width: shown() };
		sidebarWidth.dragging = true;
	}

	function drag(e: PointerEvent) {
		if (sidebarWidth.dragging) sidebarWidth.set(from.width + e.clientX - from.x);
	}

	function stop() {
		if (!sidebarWidth.dragging) return;
		sidebarWidth.dragging = false;
		sidebarWidth.save();
	}

	function reset() {
		sidebarWidth.reset();
		sidebarWidth.save();
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.altKey || e.ctrlKey || e.shiftKey || e.metaKey) return;
		if (e.key === 'ArrowLeft') sidebarWidth.set(sidebarWidth.current - STEP);
		else if (e.key === 'ArrowRight') sidebarWidth.set(sidebarWidth.current + STEP);
		else if (e.key === 'Home') sidebarWidth.set(sidebarWidth.min);
		else if (e.key === 'End') sidebarWidth.set(sidebarWidth.max);
		else return;
		e.preventDefault();
		sidebarWidth.save();
	}
</script>

<!-- A separator that can be moved is interactive, which Svelte does not know. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions -->
<div
	bind:this={handle}
	role="separator"
	aria-orientation="vertical"
	aria-label={t('Resize sidebar')}
	aria-valuenow={sidebarWidth.current}
	aria-valuemin={sidebarWidth.min}
	aria-valuemax={sidebarWidth.max}
	title={t('Drag to resize, double-click to reset')}
	tabindex="0"
	class={cn(
		'after:bg-ring absolute inset-y-0 -right-1.5 z-20 hidden w-2 cursor-col-resize touch-none outline-hidden group-data-[state=collapsed]:hidden md:block',
		'after:absolute after:inset-y-0 after:left-0.5 after:w-0.5 after:opacity-0 after:transition-opacity hover:after:opacity-100 focus-visible:after:opacity-100',
		sidebarWidth.dragging && 'after:opacity-100'
	)}
	onpointerdown={start}
	onpointermove={drag}
	onlostpointercapture={stop}
	ondblclick={reset}
	{onkeydown}
></div>
