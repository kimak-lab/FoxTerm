<script lang="ts">
	import * as ResizablePrimitive from "paneforge";
	import { cn } from "#lib/utils.js";

	let {
		ref = $bindable(null),
		this: paneGroup = $bindable(),
		class: className,
		...restProps
	}: ResizablePrimitive.PaneGroupProps & {
		this?: ResizablePrimitive.PaneGroup;
	} = $props();

	export const getLayout = () => paneGroup?.getLayout() ?? [];
	export const setLayout = (sizes: number[]) => paneGroup?.setLayout(sizes);
</script>

<ResizablePrimitive.PaneGroup
	bind:ref
	bind:this={paneGroup}
	data-slot="resizable-pane-group"
	class={cn(
		"flex h-full w-full data-[direction=vertical]:flex-col",
		className
	)}
	{...restProps}
/>
