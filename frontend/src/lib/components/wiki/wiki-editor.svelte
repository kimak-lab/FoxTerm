<script lang="ts">
	import LinkIcon from '@lucide/svelte/icons/link';
	import { untrack } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import Markdown from '#lib/components/wiki/markdown.svelte';
	import PageList from '#lib/components/wiki/page-list.svelte';
	import { lineHunks, sizeText, textLines } from '#lib/domain/viewer.ts';
	import { hasSecret, linkText, MAX_BODY, MAX_TITLE } from '#lib/domain/wiki.ts';
	import type { WikiEditor } from '#lib/infra/editor.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { formatDateTime, t, tn } from '#lib/domain/i18n/index.ts';

	let editor: WikiEditor | undefined;
	let preview = $state(false);
	let linking = $state(false);
	let failed = $state(false);

	const e = $derived(wiki.editing!);
	const size = $derived(new TextEncoder().encode(e.text).length);
	const secret = $derived(hasSecret(e.text) || hasSecret(e.title));
	const theirs = $derived(wiki.theirs?.page);
	/** Where the two texts differ, from what the user has written. */
	const hunks = $derived.by(() => {
		if (!theirs) return [];
		const [a, b] = [textLines(e.text), textLines(theirs.body)];
		return lineHunks(a, b).map((h) => ({ ...h, mine: a.slice(h.fromA, h.toA), other: b.slice(h.fromB, h.toB) }));
	});
	const ready = $derived(!wiki.saving && !wiki.missing && size <= MAX_BODY && !!e.title.trim());
	/** Somebody has saved the page since the user began, and they have not seen it yet. */
	const newer = $derived(!theirs && !!wiki.page && !wiki.missing && wiki.page.page.id === e.id && wiki.page.page.revision > e.base);

	const mount = (node: HTMLElement) => {
		let gone = false;
		untrack(() => {
			import('#lib/infra/editor.ts')
				.then(({ createWikiEditor }) => {
					if (gone) return;
					editor = createWikiEditor(node, {
						text: e.text,
						label: t('Text of the page, in Markdown'),
						changed: (text) => wiki.write({ text }),
						save: () => save(false)
					});
					editor.focus();
				})
				.catch(() => (failed = true));
		});
		return () => {
			gone = true;
			editor?.destroy();
			editor = undefined;
		};
	};

	function save(close: boolean) {
		if (ready) void wiki.save(close);
	}

	function use(h: (typeof hunks)[number]) {
		const lines = textLines(e.text);
		lines.splice(h.fromA, h.toA - h.fromA, ...h.other);
		editor?.replace(lines.join('\n'));
	}

	/** Wherever the keyboard is, such as on a button. In the text, the editor has done it already. */
	function onkeydown(event: KeyboardEvent) {
		if (event.defaultPrevented || document.querySelector('[role=alertdialog]')) return;
		if (event.key.toLowerCase() !== 's' || !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey) return;
		event.preventDefault();
		save(false);
	}
</script>

<svelte:window {onkeydown} />

<section class="flex h-full min-h-0 flex-col" aria-label={t('Edit {title}', { title: e.title })}>
	<div class="flex shrink-0 flex-wrap items-center gap-2 border-b px-4 py-2">
		<Input
			class="min-w-48 flex-1 font-medium"
			value={e.title}
			maxlength={MAX_TITLE}
			aria-label={t('Title')}
			oninput={(event) => wiki.write({ title: event.currentTarget.value })}
		/>
		<Popover.Root bind:open={linking}>
			<Popover.Trigger>
				{#snippet child({ props })}
					<Button {...props} variant="outline" size="sm" disabled={preview}><LinkIcon /> {t('Link to a page')}</Button>
				{/snippet}
			</Popover.Trigger>
			<Popover.Content class="w-80 p-0" align="end" onCloseAutoFocus={(event) => event.preventDefault()}>
				<PageList
					pages={wiki.pages}
					onselect={(id) => {
						linking = false;
						const title = wiki.pages.find((p) => p.id === id)?.title ?? '';
						editor?.insert((selected) => `[${selected || linkText(title)}](wiki:${id})`);
					}}
				/>
			</Popover.Content>
		</Popover.Root>
		<Button variant="outline" size="sm" aria-pressed={preview} onclick={() => (preview = !preview)}>{t('Preview')}</Button>
		<Button variant="outline" size="sm" onclick={() => wiki.discard()}>{wiki.changed || wiki.page?.draft ? t('Discard…') : t('Cancel')}</Button>
		<Button size="sm" disabled={!ready} title="Ctrl+S" onclick={() => save(true)}>{theirs ? t('Save my version') : t('Save')}</Button>
	</div>

	{#if wiki.missing}
		<div class="flex items-center gap-3 border-b bg-amber-500/10 px-4 py-2 text-sm" role="alert">
			<p class="min-w-0 flex-1">{t('Somebody has deleted this page while you were writing. What you have written is still here.')}</p>
			<Button variant="outline" size="sm" disabled={!wiki.writable} onclick={() => wiki.saveAsNew()}>{t('Save as a new page')}</Button>
		</div>
	{/if}
	{#if newer}
		<p class="border-b bg-amber-500/10 px-4 py-2 text-sm" role="status">{t('{name} has saved this page while you were writing. When you save, you see first what is different.', { name: wiki.page!.page.editor || t('Somebody') })}</p>
	{/if}
	{#if secret}
		<p class="border-b bg-amber-500/10 px-4 py-2 text-sm" role="status">{t('This looks like it has a password or a key in it. Everybody in the organization and whoever runs the server can read it, also later in the history.')}</p>
	{/if}
	{#if size > MAX_BODY}
		<p class="text-destructive bg-destructive/10 border-b px-4 py-2 text-sm" role="alert">{t('This page is too long to be saved: {size} of at most 256 KB. Move a part of it to another page.', { size: sizeText(size) })}</p>
	{/if}

	{#if theirs}
		<div class="max-h-[45%] shrink-0 overflow-y-auto border-b bg-amber-500/5 px-4 py-3 text-sm" role="region" aria-label={t('What is different')}>
			<p role="alert">{t('{name} has saved this page on {time}, while you were writing. Nothing was saved yet. Look at what is different, take what you need, and save again.', { name: theirs.editor || t('Somebody'), time: formatDateTime(theirs.edited as string) })}</p>
			{#if theirs.title !== e.title}<p class="mt-2">{t('Their title: {title}', { title: theirs.title })}</p>{/if}
			{#if !hunks.length}<p class="text-muted-foreground mt-2">{t('The text is the same.')}</p>{/if}
			<div class="mt-3 grid gap-3">
				{#each hunks as h, n (n)}
					<div class="bg-background overflow-hidden rounded-md border" role="group" aria-label={t('Difference {number} of {count}', { number: n + 1, count: hunks.length })}>
						<div class="bg-muted/50 flex items-center gap-2 px-2 py-1 text-xs">
							<span class="flex-1">{t('Line {line}', { line: h.fromA + 1 })}</span>
							<Button variant="outline" size="xs" disabled={preview} onclick={() => use(h)}>{t('Use theirs')}</Button>
						</div>
						{#each [{ who: t('Yours'), lines: h.mine, color: 'bg-emerald-500/15' }, { who: t('Theirs'), lines: h.other, color: 'bg-blue-500/15' }] as side (side.color)}
							<div class="flex gap-2 px-2 py-1 font-mono text-xs {side.color}">
								<span class="w-14 shrink-0 font-sans">{side.who}</span>
								<span class="min-w-0 flex-1 whitespace-pre-wrap wrap-anywhere select-text">{#if side.lines.length}{side.lines.slice(0, 200).join('\n')}{#if side.lines.length > 200}<br />{tn(side.lines.length - 200, 'and {count} more line', 'and {count} more lines')}{/if}{:else}<i class="text-muted-foreground font-sans">{t('nothing')}</i>{/if}</span>
							</div>
						{/each}
					</div>
				{/each}
			</div>
		</div>
	{/if}

	<div class="relative min-h-0 flex-1">
		<!-- It stays while the preview is over it, so that undoing still works. -->
		<div class="h-full font-mono text-[13px]" inert={preview} {@attach mount}></div>
		{#if failed}<p class="text-destructive p-4 text-sm" role="alert">{t('The editor could not be loaded. Restart FoxTerm.')}</p>{/if}
		{#if preview}
			<div class="bg-background absolute inset-0 overflow-y-auto px-6 py-4">
				<Markdown text={e.text} onlink={() => {}} exists={(id) => wiki.pages.some((p) => p.id === id)} />
			</div>
		{/if}
	</div>
	<p class="text-muted-foreground shrink-0 border-t px-4 py-1 text-xs" role="status">
		{wiki.saving ? t('Saving…') : wiki.said || t('What you write is kept on this computer until you save it.')}
	</p>
</section>
