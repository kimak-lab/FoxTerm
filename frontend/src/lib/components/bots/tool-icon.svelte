<script lang="ts">
	import CommandIcon from '@lucide/svelte/icons/terminal';
	import EditIcon from '@lucide/svelte/icons/file-pen-line';
	import MessageIcon from '@lucide/svelte/icons/message-square-text';
	import OtherIcon from '@lucide/svelte/icons/wrench';
	import ReadIcon from '@lucide/svelte/icons/file-text';
	import SearchIcon from '@lucide/svelte/icons/search';
	import WebIcon from '@lucide/svelte/icons/globe';

	/** The text next to it says what it means. */
	let { action, class: className }: { action: string; class?: string } = $props();

	const icons: Record<string, typeof OtherIcon> = { read: ReadIcon, search: SearchIcon, edit: EditIcon, command: CommandIcon, web: WebIcon, message: MessageIcon };
	const Icon = $derived(icons[action] ?? OtherIcon);
</script>

<Icon class={className} aria-hidden="true" />
