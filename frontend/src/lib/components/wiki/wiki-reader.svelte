<script lang="ts">
	import MoreIcon from '@lucide/svelte/icons/ellipsis';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import { tick } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import Markdown from '#lib/components/wiki/markdown.svelte';
	import { above } from '#lib/domain/wiki.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	let box = $state<HTMLElement>();

	const open = $derived(wiki.page!);
	const page = $derived(open.page);
	const path = $derived(above(wiki.pages, page.id));
	const ids = $derived(new Set(wiki.pages.map((p) => p.id)));

	// Another page starts at its beginning.
	$effect(() => {
		void page.id;
		if (box) box.scrollTop = 0;
	});

	$effect(() => {
		const part = wiki.part;
		if (!part) return;
		void tick().then(() => {
			const heading = box?.querySelector<HTMLElement>(`[data-part="${CSS.escape(part.name)}"]`);
			heading?.scrollIntoView({ block: 'start' });
			heading?.focus({ preventScroll: true });
		});
	});
</script>

<article bind:this={box} class="h-full overflow-y-auto" aria-label={page.title}>
	<div class="mx-auto grid max-w-4xl gap-4 px-6 py-5">
		<header class="grid gap-1">
			{#if path.length}
				<nav class="text-muted-foreground flex flex-wrap gap-1 text-xs" aria-label={t('Pages above this one')}>
					{#each path as p (p.id)}<button type="button" class="hover:text-foreground max-w-60 truncate hover:underline" onclick={() => wiki.select(p.id)}>{p.title}</button><span aria-hidden="true">/</span>{/each}
				</nav>
			{/if}
			<div class="flex items-start gap-2">
				<h2 class="min-w-0 flex-1 text-2xl font-semibold wrap-anywhere select-text">{page.title}</h2>
				<Button size="sm" variant="outline" disabled={!wiki.writable} title={wiki.writable ? undefined : t('The server has to answer first.')} onclick={() => wiki.edit()}><PencilIcon /> {t('Edit')}</Button>
				<DropdownMenu.Root>
					<DropdownMenu.Trigger>
						{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label={t('More for this page')} title={t('More')}><MoreIcon /></Button>{/snippet}
					</DropdownMenu.Trigger>
					<DropdownMenu.Content align="end" class="min-w-44">
						{#each wiki.actionsOf(page) as a (a.label)}
							<DropdownMenu.Item disabled={a.disabled} variant={a.danger ? 'destructive' : 'default'} onSelect={() => void a.run()}>{a.label}</DropdownMenu.Item>
						{/each}
					</DropdownMenu.Content>
				</DropdownMenu.Root>
			</div>
			<p class="text-muted-foreground text-xs">
				{page.agent
					? t('Changed by {name}, through {agent}, on {time}', { name: page.editor || t('Somebody'), agent: page.agent, time: formatDateTime(page.edited as string) })
					: t('Changed by {name} on {time}', { name: page.editor || t('Somebody'), time: formatDateTime(page.edited as string) })}
			</p>
		</header>
		{#if open.draft}
			<div class="flex flex-wrap items-center gap-2 rounded-lg border border-amber-500/70 px-3 py-2 text-sm" role="status">
				<p class="min-w-0 flex-1">{t('You have changed this page on {time}, and not saved it.', { time: formatDateTime(open.draft.time as string) })}</p>
				<Button size="sm" variant="outline" onclick={() => wiki.edit()}>{t('Continue')}</Button>
				<Button size="sm" variant="ghost" onclick={() => wiki.discard()}>{t('Discard…')}</Button>
			</div>
		{/if}
		{#if page.body.trim()}
			<Markdown text={page.body} onlink={(address, text) => wiki.follow(address, text)} exists={(id) => ids.has(id)} />
		{:else}
			<p class="text-muted-foreground text-sm">{t('This page is empty.')}</p>
		{/if}
	</div>
</article>
