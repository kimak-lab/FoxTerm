<script lang="ts">
	import { createDraggable } from '@dnd-kit/svelte';
	import type { Snippet } from 'svelte';

	interface Props {
		id: string;
		/** Attach the first to the element, and the second to the part of it that starts a drag. */
		children: Snippet<[Pick<ReturnType<typeof createDraggable>, 'attach' | 'attachHandle'>]>;
	}

	let { id, children }: Props = $props();

	// For each item of a list, because a component can only have a fixed number of them.
	const draggable = createDraggable({
		get id() {
			return id;
		}
	});
</script>

{@render children(draggable)}
