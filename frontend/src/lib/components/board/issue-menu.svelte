<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { asksForMenu, openMenu } from '#lib/components/common/context-menu-key.ts';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import { issueKey, step, type Move } from '#lib/domain/board.ts';
	import type { Card } from '#lib/domain/types.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	// One menu for all issues inside: one for each would make a large board slow to open.
	let { children, class: className }: { children: Snippet; class?: string } = $props();

	let card = $state.raw<Card>();
	let root = $state<HTMLElement | null>(null);
	/** Whether the focus goes back to the card, which can be somewhere else by then. */
	let back = false;

	/** All chosen issues, if this is one of them. */
	const these = $derived(card && boards.picked.has(card.id) ? boards.all.filter((c) => boards.picked.has(c.id)) : card ? [card] : []);
	const column = $derived(card ? boards.cards.filter((c) => c.column === card!.column && c.kind !== 'epic') : []);

	const find = (e: Event) => {
		const id = (e.target as HTMLElement).closest<HTMLElement>('[data-card]')?.dataset.card;
		return id ? (boards.cards.find((c) => c.id === id) ?? boards.all.find((c) => c.id === id)) : undefined;
	};

	function aim(e: MouseEvent) {
		card = find(e);
		if (card) return;
		e.preventDefault();
		e.stopPropagation();
	}

	function onkeydown(e: KeyboardEvent) {
		const at = (e.target as HTMLElement).closest<HTMLElement>('[data-card]');
		if (!at || !asksForMenu(e)) return;
		e.preventDefault();
		openMenu(at);
	}

	function move(m: Move | undefined) {
		back = true;
		void boards.move(m);
	}

	async function focus(e: Event) {
		e.preventDefault();
		if (!back || !card) return;
		back = false;
		await tick();
		const at = root?.querySelector<HTMLElement>(`[data-card="${card.id}"]`);
		(at?.querySelector<HTMLElement>('[role=button], button') ?? at)?.focus();
	}
</script>

<ContextMenu.Root>
	<ContextMenu.Trigger>
		{#snippet child({ props })}
			<!-- svelte-ignore a11y_no_static_element_interactions -->
			<div {...props} bind:this={root} class={className} oncontextmenucapture={aim} {onkeydown}>{@render children()}</div>
		{/snippet}
	</ContextMenu.Trigger>
	<ContextMenu.Content class="min-w-44" onCloseAutoFocus={focus}>
		{#if card}
			{const one = $derived(these.length === 1)}
			{const disabled = $derived(!boards.writable)}
			{#if one}<ContextMenu.Item onSelect={() => void detail.show(card!.id)}>{t('Open')}</ContextMenu.Item>{/if}
			{#if these.some((c) => c.kind !== 'epic')}
				<ContextMenu.Sub>
					<ContextMenu.SubTrigger {disabled}>{t('Move to')}</ContextMenu.SubTrigger>
					<ContextMenu.SubContent class="max-w-64">
						<ContextMenu.RadioGroup value={one ? card.column : ''}>
							{#each boards.columns as c (c.id)}
								<ContextMenu.RadioItem value={c.id} closeOnSelect onSelect={() => move({ ids: these.filter((i) => i.kind !== 'epic').map((i) => i.id), to: c.id })}><span class="truncate">{c.name}</span></ContextMenu.RadioItem>
							{/each}
						</ContextMenu.RadioGroup>
					</ContextMenu.SubContent>
				</ContextMenu.Sub>
			{/if}
			{#if one && card.kind !== 'epic'}
				{#each [{ label: t('Move to top'), to: step(column, card.id, 'top') }, { label: t('Move up'), to: step(column, card.id, 'up') }, { label: t('Move down'), to: step(column, card.id, 'down') }, { label: t('Move to bottom'), to: step(column, card.id, 'bottom') }] as s (s.label)}
					<ContextMenu.Item disabled={disabled || !s.to} onSelect={() => move(s.to)}>{s.label}</ContextMenu.Item>
				{/each}
			{/if}
			<ContextMenu.Separator />
			{#if boards.me}
				<ContextMenu.Item disabled={disabled || these.every((c) => c.assignee === boards.me)} onSelect={() => void boards.change(these, 'assignee', boards.me)}>{t('Assign to me')}</ContextMenu.Item>
			{/if}
			{#if one}<ContextMenu.Item onSelect={() => void shell.copy(issueKey(boards.board, card!))}>{t('Copy key')}</ContextMenu.Item>{/if}
			<ContextMenu.Separator />
			<ContextMenu.Item variant="destructive" {disabled} onSelect={() => boards.askDelete(these)}>{t('Delete…')}</ContextMenu.Item>
		{/if}
	</ContextMenu.Content>
</ContextMenu.Root>
