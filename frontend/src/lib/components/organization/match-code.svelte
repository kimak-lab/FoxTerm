<script lang="ts">
	// The code that two people compare. It breaks in the middle where there is no room for all of it.
	let { code, class: className = '' }: { code: string; class?: string } = $props();
	const groups = $derived(code.split('-'));
	const half = $derived(Math.ceil(groups.length / 2));
</script>

<p class="font-mono tracking-widest select-text {className}"
	><span class="inline-block">{groups.slice(0, half).join('-')}{groups.length > half ? '-' : ''}</span><span class="inline-block">{groups.slice(half).join('-')}</span></p
>
