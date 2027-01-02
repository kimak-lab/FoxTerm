<script lang="ts">
	import IssueImage from '#lib/components/board/issue-image.svelte';
	import Markdown from '#lib/components/wiki/markdown.svelte';
	import { detail } from '#lib/state/issue.svelte.ts';

	let { text }: { text: string } = $props();
</script>

<Markdown {text} onlink={(address, shown) => void detail.follow(address, shown)} exists={() => true}>
	{#snippet image(id, name)}<IssueImage {id} {name} />{/snippet}
</Markdown>
