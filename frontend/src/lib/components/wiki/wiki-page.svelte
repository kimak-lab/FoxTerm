<script lang="ts">
	import BookIcon from '@lucide/svelte/icons/book-open';
	import MoreIcon from '@lucide/svelte/icons/ellipsis';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import type { Snippet } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as DropdownMenu from '#lib/components/ui/dropdown-menu/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Resizable from '#lib/components/ui/resizable/index.js';
	import WikiDialogs from '#lib/components/wiki/wiki-dialogs.svelte';
	import WikiEditor from '#lib/components/wiki/wiki-editor.svelte';
	import WikiHistory from '#lib/components/wiki/wiki-history.svelte';
	import WikiReader from '#lib/components/wiki/wiki-reader.svelte';
	import WikiTrash from '#lib/components/wiki/wiki-trash.svelte';
	import WikiTree from '#lib/components/wiki/wiki-tree.svelte';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { formatDateTime, t, tm, tn } from '#lib/domain/i18n/index.ts';

	$effect(() => wiki.connect());

	const view = $derived(wiki.view);
</script>

{#snippet empty(title: string, text: string, buttons?: Snippet)}
	<Empty.Root class="h-full">
		<Empty.Header>
			<Empty.Media variant="icon"><BookIcon /></Empty.Media>
			<Empty.Title>{title}</Empty.Title>
			<Empty.Description>{text}</Empty.Description>
		</Empty.Header>
		{#if buttons}<Empty.Content>{@render buttons()}</Empty.Content>{/if}
	</Empty.Root>
{/snippet}

{#snippet begin()}
	<div class="flex flex-wrap justify-center gap-2">
		<Button disabled={!wiki.writable} onclick={() => (wiki.adding = { parent: '' })}>{t('New page')}</Button>
		<Button variant="outline" disabled={!wiki.writable} onclick={() => (wiki.importing = { parent: '' })}>{t('Import Markdown files…')}</Button>
	</div>
{/snippet}

<div class="flex h-full min-h-0 flex-col">
	{#if view && !view.old && view.ready}
		{#if view.silent}
			<p class="border-b bg-amber-500/10 px-3 py-1 text-xs" role="status">{t('The server does not answer. These are the pages of {time}. You can read and search them, but not save anything.', { time: formatDateTime(view.checked as string) })}</p>
		{:else if view.problem}
			<p class="border-b bg-amber-500/10 px-3 py-1 text-xs wrap-anywhere" role="status">{t('The newest pages could not be fetched: {problem}', { problem: tm(view.problem) })}</p>
		{/if}
		{#if view.older}
			<div class="flex flex-wrap items-center gap-2 border-b bg-amber-500/10 py-1 pr-2 pl-3 text-xs" role="status">
				<p class="min-w-0 flex-1">{tn(view.older, 'The server was restored from a backup. This computer still has {count} page that is newer or not there anymore.', 'The server was restored from a backup. This computer still has {count} pages that are newer or not there anymore.')}</p>
				<Button variant="outline" size="xs" onclick={() => wiki.export(true)}>{t('Export them…')}</Button>
				<Button variant="ghost" size="xs" onclick={() => wiki.askDropOlder()}>{t('Forget them…')}</Button>
			</div>
		{/if}
	{/if}
	{#if wiki.error}
		<div class="text-destructive bg-destructive/10 flex items-center gap-2 border-b py-1 pr-2 pl-3 text-xs" role="alert">
			<p class="min-w-0 flex-1 wrap-anywhere">{wiki.error}</p>
			<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss error')} title={t('Dismiss')} onclick={() => (wiki.error = '')}><XIcon /></Button>
		</div>
	{/if}
	{#if wiki.said && !wiki.editing}
		<div class="flex items-center gap-2 border-b py-1 pr-2 pl-3 text-xs" role="status">
			<p class="min-w-0 flex-1 wrap-anywhere select-text">{wiki.said}</p>
			<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss')} title={t('Dismiss')} onclick={() => (wiki.said = '')}><XIcon /></Button>
		</div>
	{/if}

	<div class="min-h-0 flex-1">
		{#if !wiki.place}
			{@render empty(t('No organization'), t('A wiki belongs to an organization. Join one in the settings first.'))}
		{:else if !view}
			<p class="text-muted-foreground p-4 text-sm" role="status">{wiki.error ? '' : t('Loading…')}</p>
		{:else if view.old && !view.pages?.length}
			{@render empty(t('This server has no wiki yet'), t('It is an older version. Ask whoever runs it to update it.'))}
		{:else if !view.ready}
			{@render empty(t('Getting the pages'), view.silent ? t('The server does not answer. FoxTerm keeps trying.') : view.problem ? tm(view.problem) : t('This computer gets all pages once, and then only what has changed.'))}
		{:else if !view.pages?.length && wiki.showing !== 'trash' && !wiki.editing}
			<div class="flex h-full flex-col">
				<div class="min-h-0 flex-1">
					{@render empty(t('Write the first page'), t('Everybody in {organization} can read and change these pages, on all their computers. Whoever runs the server can read them too, so do not write passwords here.', { organization: wiki.name }), begin)}
				</div>
				<div class="p-2"><Button variant="ghost" size="sm" disabled={!wiki.writable} onclick={() => (wiki.showing = 'trash')}>{t('Trash')}</Button></div>
			</div>
		{:else}
			<Resizable.PaneGroup direction="horizontal" autoSaveId="wiki">
				<Resizable.Pane defaultSize={26} minSize={15} maxSize={50}>
					<div class="flex h-full flex-col">
						<div class="flex shrink-0 items-center gap-1 border-b p-2">
							<Input
								type="search"
								class="h-8 min-w-0 flex-1"
								placeholder={t('Search the wiki')}
								aria-label={t('Search the wiki')}
								value={wiki.query}
								oninput={(e) => void wiki.search(e.currentTarget.value)}
								onkeydown={(e) => {
									if (e.key === 'Escape' && wiki.query) void wiki.search('');
									else if (e.key === 'Enter' && wiki.hits?.length) void wiki.select(wiki.hits[0].id);
								}}
							/>
							<Button variant="ghost" size="icon-sm" disabled={!wiki.writable} aria-label={t('New page')} title={t('New page')} onclick={() => (wiki.adding = { parent: '' })}><PlusIcon /></Button>
							<DropdownMenu.Root>
								<DropdownMenu.Trigger>
									{#snippet child({ props })}<Button {...props} variant="ghost" size="icon-sm" aria-label={t('More for the wiki')} title={t('More')}><MoreIcon /></Button>{/snippet}
								</DropdownMenu.Trigger>
								<DropdownMenu.Content align="end" class="min-w-44">
									<DropdownMenu.Item disabled={!wiki.writable} onSelect={() => (wiki.importing = { parent: '' })}>{t('Import Markdown files…')}</DropdownMenu.Item>
									<DropdownMenu.Item disabled={!view.pages?.length} onSelect={() => void wiki.export(false)}>{t('Export as Markdown files…')}</DropdownMenu.Item>
									<DropdownMenu.Separator />
									<DropdownMenu.Item
										disabled={!wiki.writable}
										onSelect={() => {
											wiki.leave();
											wiki.showing = 'trash';
										}}>{t('Trash')}</DropdownMenu.Item
									>
								</DropdownMenu.Content>
							</DropdownMenu.Root>
						</div>
						<div class="min-h-0 flex-1 py-1">
							{#if wiki.hits}
								<div class="h-full overflow-y-auto px-1">
									<p class="text-muted-foreground px-2 py-1 text-xs" role="status">{tn(wiki.hits.length, '{count} page found', '{count} pages found')}</p>
									<ul>
										{#each wiki.hits as h (h.id)}
											<li>
												<button type="button" class="hover:bg-muted focus-visible:ring-ring w-full rounded-md px-2 py-1.5 text-left outline-hidden focus-visible:ring-1" aria-current={h.id === wiki.selected} onclick={() => wiki.select(h.id)}>
													<span class="block truncate text-sm">{h.title}</span>
													{#if h.above?.length}<span class="text-muted-foreground block truncate text-xs">{h.above.join(' / ')}</span>{/if}
													<span class="text-muted-foreground line-clamp-2 text-xs wrap-anywhere">{h.text}</span>
												</button>
											</li>
										{/each}
									</ul>
								</div>
							{:else}
								<WikiTree />
							{/if}
						</div>
					</div>
				</Resizable.Pane>
				<Resizable.Handle withHandle aria-label={t('Resize the list of pages')} />
				<Resizable.Pane minSize={40}>
					{#if wiki.editing}
						{#key wiki.editing.id}<WikiEditor />{/key}
					{:else if wiki.showing === 'trash'}
						<WikiTrash />
					{:else if wiki.missing}
						{@render empty(t('This page is not there anymore'), t('Somebody may have deleted it. It can be in the trash.'), toTrash)}
					{:else if !wiki.page}
						{#if !wiki.selected}{@render empty(t('Choose a page'), t('Or search for a word.'))}{/if}
					{:else if wiki.showing === 'history'}
						{#key wiki.page.page.id}<WikiHistory />{/key}
					{:else}
						<WikiReader />
					{/if}
				</Resizable.Pane>
			</Resizable.PaneGroup>
		{/if}
	</div>
</div>

{#snippet toTrash()}
	<Button variant="outline" disabled={!wiki.writable} onclick={() => (wiki.showing = 'trash')}>{t('Show the trash')}</Button>
{/snippet}

<WikiDialogs />
