<script lang="ts">
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import Choice, { type Option } from '#lib/components/board/choice.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import { Kbd } from '#lib/components/ui/kbd/index.js';
	import { kindLabel, LABEL_COLORS, memberName, type Filter } from '#lib/domain/board.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let input = $state<HTMLInputElement | null>(null);

	const parts = $derived<{ part: keyof Filter; label: string; options: Option[] }[]>([
		{ part: 'people', label: t('Assignee'), options: [{ value: '', label: t('Unassigned') }, ...boards.members.map((m) => ({ value: m.id, label: memberName(m), person: true }))] },
		{ part: 'epics', label: t('Epic'), options: [{ value: '', label: t('No epic') }, ...boards.epics.map((e) => ({ value: e.id, label: e.title, kind: 'epic' }))] },
		{ part: 'kinds', label: t('Type'), options: (['story', 'task', 'bug'] as const).map((kind) => ({ value: kind, label: t(kindLabel[kind]), kind })) },
		{ part: 'labels', label: t('Label'), options: boards.labels.map((l) => ({ value: l.id, label: l.name, color: LABEL_COLORS[l.color] })) }
	]);

	function toggle(part: keyof Filter, value: string) {
		const list = boards.filter[part];
		boards.filter[part] = list.includes(value) ? list.filter((v) => v !== value) : [...list, value];
	}

	/** A slash goes to the search, unless the user is writing. */
	function onkeydown(e: KeyboardEvent) {
		if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return;
		if ((e.target as HTMLElement).closest?.('input, textarea, [contenteditable=true], [role=dialog], [role=alertdialog], [role=menu]')) return;
		e.preventDefault();
		input?.focus();
	}
</script>

<svelte:window {onkeydown} />

<div class="flex flex-wrap items-center gap-2" role="search">
	<InputGroup.Root class="h-7 w-52">
		<InputGroup.Addon><SearchIcon /></InputGroup.Addon>
		<InputGroup.Input
			bind:ref={input}
			placeholder={t('Search')}
			aria-label={t('Search issues')}
			value={boards.query}
			oninput={(e) => void boards.search(e.currentTarget.value)}
			onkeydown={(e) => {
				if (e.key === 'Escape' && boards.query) void boards.search('');
			}}
		/>
		<InputGroup.Addon align="inline-end">
			{#if boards.query}
				<InputGroup.Button size="icon-xs" aria-label={t('Clear search')} title={t('Clear search')} onclick={() => void boards.search('')}><XIcon /></InputGroup.Button>
			{:else}
				<Kbd>/</Kbd>
			{/if}
		</InputGroup.Addon>
	</InputGroup.Root>
	{#each parts as p (p.part)}
		{#if p.options.length > 1 || boards.filter[p.part].length}
			<Choice label={p.label} options={p.options} value={boards.filter[p.part]} multiple compact onselect={(v) => toggle(p.part, v)} />
		{/if}
	{/each}
	{#if boards.filtered}<Button variant="ghost" size="sm" onclick={() => boards.clear()}>{t('Clear')}</Button>{/if}
</div>
