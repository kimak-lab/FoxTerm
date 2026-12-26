<script lang="ts">
	import '../app.css';
	import ScreenView from '#lib/components/screen/screen-view.svelte';
	import type { LayoutProps } from './$types';

	let { children }: LayoutProps = $props();

	// A window with the screen of another computer shows nothing else, see screen.go. It is the same page,
	// because a window of the app can only go to that one.
	const screen = new URLSearchParams(location.search).has('screen');
</script>

{#if screen}<ScreenView />{:else}{@render children()}{/if}
