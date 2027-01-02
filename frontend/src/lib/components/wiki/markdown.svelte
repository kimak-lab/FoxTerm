<script lang="ts">
	import type { Snippet } from 'svelte';
	import CodeBlock from '#lib/components/wiki/code-block.svelte';
	import { imageOf } from '#lib/domain/board.ts';
	import { plainText, type Block, type Inline } from '#lib/domain/markdown.ts';
	import { linkOf } from '#lib/domain/wiki.ts';
	import { parseMarkdown } from '#lib/infra/markdown.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		text: string;
		/** The user follows a link. */
		onlink: (address: string, text: string) => void;
		/** Whether there is a page with this ID. */
		exists: (page: string) => boolean;
		/** Shows an image that the text has as image:ID. Without this, it is only named. */
		image?: Snippet<[id: string, name: string]>;
	}

	// Colleagues write these pages, and this window can type into terminals. Only the elements below are ever made, and
	// never one from a string.
	let { text, onlink, exists, image }: Props = $props();

	const blocks = $derived(parseMarkdown(text));
	const alignment = { left: 'text-left', center: 'text-center', right: 'text-right' };
	const size = ['', 'mt-6 text-2xl', 'mt-6 text-xl', 'mt-5 text-lg', 'mt-4 text-base', 'mt-4 text-sm', 'text-muted-foreground mt-4 text-sm'];
</script>

{#snippet link(address: string, shown: string, children: Inline[] | string)}
	{const to = $derived(linkOf(address))}
	{const lost = $derived(!!to && 'page' in to && !exists(to.page))}
	{#if to && !lost}
		<!-- Not an address that the window could go to. -->
		<button
			type="button"
			role="link"
			class="text-primary inline cursor-pointer text-left underline underline-offset-4 hover:decoration-2"
			title={'url' in to ? to.url : undefined}
			onclick={() => onlink(address, shown)}>{#if typeof children === 'string'}{children}{:else}{@render inline(children, true)}{/if}</button
		>
	{:else}
		<span class="text-muted-foreground underline decoration-dotted underline-offset-4" title={lost ? t('This page is not there anymore.') : t('This link cannot be opened: {address}', { address })}
			>{#if typeof children === 'string'}{children}{:else}{@render inline(children, true)}{/if}</span
		>
	{/if}
{/snippet}

{#snippet inline(list: Inline[], inLink = false)}
	{#each list as i, n (n)}{@render piece(i, inLink)}{/each}
{/snippet}

<!-- Without spaces between the elements, because they would show. -->
{#snippet piece(i: Inline, inLink: boolean)}
	{#if i.type === 'text'}{i.text}{:else if i.type === 'code'}<code class="bg-muted rounded px-1 py-0.5 font-mono text-[0.9em] wrap-anywhere">{i.text}</code
		>{:else if i.type === 'strong'}<strong class="font-semibold">{@render inline(i.children, inLink)}</strong>{:else if i.type === 'em'}<em>{@render inline(i.children, inLink)}</em
		>{:else if i.type === 'strike'}<s>{@render inline(i.children, inLink)}</s>{:else if i.type === 'break'}<br />{:else if i.type === 'image'}{@render picture(i.address, i.text, inLink)}{:else if i.type === 'link'}{#if inLink}{@render inline(i.children, true)}{:else}{@render link(i.address, plainText(i.children), i.children)}{/if}{/if}
{/snippet}

{#snippet picture(address: string, name: string, inLink: boolean)}
	{const own = $derived(imageOf(address))}
	{const shown = $derived(t('Picture: {name}', { name: name || address }))}
	{#if inLink}{shown}{:else if image && own}{@render image(own, name)}{:else}{@render link(address, shown, shown)}{/if}
{/snippet}

{#snippet block(b: Block)}
	{#if b.type === 'heading'}
		<!-- The title of the page is the first heading of the window. -->
		<svelte:element this={`h${Math.min(b.level + 2, 6)}`} data-part={b.slug} tabindex="-1" class={cn('scroll-mt-4 font-semibold outline-hidden first:mt-0', size[b.level])}>{@render inline(b.children)}</svelte:element>
	{:else if b.type === 'paragraph'}
		<p>{@render inline(b.children)}</p>
	{:else if b.type === 'code'}
		<CodeBlock text={b.text} language={b.language} />
	{:else if b.type === 'html'}
		<pre class="text-muted-foreground font-mono text-xs whitespace-pre-wrap">{b.text}</pre>
	{:else if b.type === 'quote'}
		<blockquote class="text-muted-foreground grid gap-3 border-l-2 pl-4">{@render all(b.blocks)}</blockquote>
	{:else if b.type === 'list'}
		<svelte:element this={b.ordered ? 'ol' : 'ul'} start={b.ordered && b.start !== 1 ? b.start : undefined} class={cn('grid gap-1.5 pl-6', b.ordered ? 'list-decimal' : 'list-disc')}>
			{#each b.items as item, n (n)}
				<li class={cn('wrap-anywhere', item.done !== undefined && 'list-none')}>
					{#if item.done !== undefined}
						<input type="checkbox" class="-ml-5 float-left mt-1 size-3.5" checked={item.done} disabled aria-label={item.done ? t('Done') : t('Not done')} />
					{/if}
					<div class="grid gap-1.5">{@render all(item.blocks)}</div>
				</li>
			{/each}
		</svelte:element>
	{:else if b.type === 'table'}
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="overflow-x-auto" role="region" aria-label={t('Table')} tabindex="0">
			<table class="border-collapse text-left">
				<thead>
					<tr>{#each b.head as cell, n (n)}<th class={cn('bg-muted/50 border px-3 py-1.5 font-medium', alignment[b.align[n] ?? 'left'])}>{@render inline(cell)}</th>{/each}</tr>
				</thead>
				<tbody>
					{#each b.rows as row, r (r)}
						<tr>{#each row as cell, n (n)}<td class={cn('border px-3 py-1.5 align-top', alignment[b.align[n] ?? 'left'])}>{@render inline(cell)}</td>{/each}</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else}
		<hr class="my-2" />
	{/if}
{/snippet}

{#snippet all(list: Block[])}
	{#each list as b, n (n)}{@render block(b)}{/each}
{/snippet}

<div class="grid min-w-0 gap-3 text-sm leading-relaxed wrap-anywhere select-text *:min-w-0 [unicode-bidi:isolate]">{@render all(blocks)}</div>
