<script lang="ts">
	import * as Avatar from '#lib/components/ui/avatar/index.js';
	import { BADGE_COLORS, colorOf, initials } from '#lib/domain/people.ts';
	import { cn } from '#lib/utils.js';

	let { id, name, size = 'sm', class: className }: { id: string; name: string; size?: 'default' | 'sm' | 'lg'; class?: string } = $props();
</script>

<!-- A tooltip for each card would make a large board slow to open. -->
<Avatar.Root {size} class={cn(size === 'sm' && 'size-5!', className)} title={name}>
	<Avatar.Fallback class={cn('text-white', size === 'sm' && 'text-[9px]!', BADGE_COLORS[colorOf(id)])} aria-hidden="true">{initials(name)}</Avatar.Fallback>
</Avatar.Root>
