<script lang="ts" module>
	import { COLORS } from '#lib/domain/bots.ts';

	/** What a bot can have, and how it looks. White text has enough contrast on all of them. */
	export const colors: Record<(typeof COLORS)[number], string> = {
		blue: 'bg-blue-600',
		green: 'bg-emerald-700',
		amber: 'bg-amber-700',
		red: 'bg-red-600',
		violet: 'bg-violet-600',
		pink: 'bg-pink-600',
		teal: 'bg-teal-700',
		gray: 'bg-neutral-600'
	};
</script>

<script lang="ts">
	import { cn } from '#lib/utils.js';

	let { name, color, class: className }: { name: string; color: string; class?: string } = $props();
</script>

<!-- The name is always next to it. -->
<span class={cn('flex size-8 shrink-0 items-center justify-center rounded-full text-sm font-semibold text-white uppercase select-none', colors[color as keyof typeof colors] ?? colors.gray, className)} aria-hidden="true">{name.charAt(0) || '?'}</span>
