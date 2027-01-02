<script lang="ts">
	import StoryIcon from '@lucide/svelte/icons/bookmark';
	import BugIcon from '@lucide/svelte/icons/bug';
	import TaskIcon from '@lucide/svelte/icons/square-check';
	import EpicIcon from '@lucide/svelte/icons/zap';
	import { kindOf } from '#lib/domain/board.ts';
	import { cn } from '#lib/utils.js';

	let { kind, class: className }: { kind: string; class?: string } = $props();

	const icons = { epic: EpicIcon, story: StoryIcon, task: TaskIcon, bug: BugIcon };
	const colors: Record<string, string> = {
		epic: 'text-violet-600 dark:text-violet-400',
		story: 'text-green-700 dark:text-green-400',
		task: 'text-blue-600 dark:text-blue-400',
		bug: 'text-red-600 dark:text-red-400'
	};
	const Icon = $derived(icons[kind as keyof typeof icons] ?? TaskIcon);
</script>

<span class={cn('relative flex shrink-0', colors[kind], className)} title={kindOf(kind)}><Icon class="size-3.5" aria-hidden="true" /><span class="sr-only">{kindOf(kind)}</span></span>
