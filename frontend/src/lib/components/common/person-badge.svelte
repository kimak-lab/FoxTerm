<script lang="ts">
	import { BADGE_COLORS, colorOf, initials, nameOf, type Someone } from '#lib/domain/people.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		person: Someone;
		/** Marks the person as typing. Whoever shows the badge also has to say so in words. */
		typing?: boolean;
		class?: string;
	}

	let { person, typing = false, class: className }: Props = $props();
</script>

<!-- The name is next to it, or in text for screen readers: the color and the initials do not tell enough. -->
<span
	aria-hidden="true"
	title={typing ? t('{names} is typing', { names: nameOf(person) }) : nameOf(person)}
	class={cn(
		'ring-background relative inline-flex size-5 shrink-0 items-center justify-center rounded-full text-[9px] leading-none font-semibold text-white ring-1 select-none',
		BADGE_COLORS[colorOf(person.id)],
		className
	)}
>
	{initials(nameOf(person))}
	{#if typing}
		<span class="bg-foreground text-background absolute -right-0.5 -bottom-0.5 rounded-full px-0.5 text-[8px] leading-[0.55rem] font-bold">…</span>
	{/if}
</span>
