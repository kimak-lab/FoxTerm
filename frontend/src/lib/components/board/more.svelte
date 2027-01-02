<script lang="ts">
	/** An empty place at the end of a list, which asks for more of it when it comes into sight. */
	let { onmore }: { onmore: () => void } = $props();

	const watch = (node: HTMLElement) => {
		const observer = new IntersectionObserver((list) => list.some((e) => e.isIntersecting) && onmore(), { rootMargin: '400px' });
		observer.observe(node);
		return () => observer.disconnect();
	};
</script>

<div class="h-px" aria-hidden="true" {@attach watch}></div>
