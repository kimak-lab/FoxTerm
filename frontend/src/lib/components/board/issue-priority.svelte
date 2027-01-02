<script lang="ts">
	import LowIcon from '@lucide/svelte/icons/chevron-down';
	import HighIcon from '@lucide/svelte/icons/chevron-up';
	import UrgentIcon from '@lucide/svelte/icons/chevrons-up';
	import MediumIcon from '@lucide/svelte/icons/equal';
	import { priorityOf } from '#lib/domain/board.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	let { priority, class: className }: { priority: string; class?: string } = $props();

	const icons = { urgent: UrgentIcon, high: HighIcon, medium: MediumIcon, low: LowIcon };
	const colors: Record<string, string> = { urgent: 'text-red-600 dark:text-red-400', high: 'text-orange-600 dark:text-orange-400', medium: 'text-muted-foreground', low: 'text-blue-600 dark:text-blue-400' };
	const Icon = $derived(icons[priority as keyof typeof icons] ?? MediumIcon);
	const label = $derived(t('Priority: {value}', { value: priorityOf(priority) }));
</script>

<span class={cn('relative flex shrink-0', colors[priority], className)} title={label}><Icon class="size-3.5" aria-hidden="true" /><span class="sr-only">{label}</span></span>
