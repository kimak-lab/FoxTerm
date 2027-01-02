<script lang="ts">
	import ImageIcon from '@lucide/svelte/icons/image-plus';
	import { untrack } from 'svelte';
	import ImageUploads from '#lib/components/board/image-uploads.svelte';
	import IssueMarkdown from '#lib/components/board/issue-markdown.svelte';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import WikiDiff from '#lib/components/wiki/wiki-diff.svelte';
	import { MAX_ISSUE_BODY, MAX_TITLE, withoutImage } from '#lib/domain/board.ts';
	import { hasSecret } from '#lib/domain/wiki.ts';
	import type { WikiEditor } from '#lib/infra/editor.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { Uploads } from '#lib/state/uploads.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let editor: WikiEditor | undefined;
	let preview = $state(false);
	let failed = $state(false);

	const uid = $props.id();
	const e = $derived(detail.editing!);
	const theirs = $derived(detail.theirs?.issue);
	const long = $derived(new TextEncoder().encode(e.text).length > MAX_ISSUE_BODY);
	const uploads = new Uploads((text) => editor?.insert(() => text));
	const ready = $derived(boards.writable && !detail.saving && !detail.missing && !long && !uploads.busy && !!e.title.trim());

	const mount = (node: HTMLElement) => {
		let gone = false;
		const paste = (event: ClipboardEvent) => {
			uploads.paste(event);
			if (event.defaultPrevented) event.stopPropagation();
		};
		// Before the editor sees it.
		node.addEventListener('paste', paste, true);
		untrack(() => {
			import('#lib/infra/editor.ts')
				.then(({ createWikiEditor }) => {
					if (gone) return;
					editor = createWikiEditor(node, { text: e.text, label: t('Description'), compact: true, changed: (text) => detail.write({ text }), save });
				})
				.catch(() => (failed = true));
		});
		return () => {
			gone = true;
			node.removeEventListener('paste', paste, true);
			editor?.destroy();
			editor = undefined;
		};
	};

	function save() {
		if (ready) void detail.save();
	}

	/** Wherever the keyboard is, such as on a button. In the text, the editor has done it already. */
	function onkeydown(event: KeyboardEvent) {
		if (event.defaultPrevented || document.querySelector('[role=alertdialog]')) return;
		if (event.key.toLowerCase() !== 's' || !(event.ctrlKey || event.metaKey) || event.shiftKey || event.altKey) return;
		event.preventDefault();
		save();
	}
</script>

<svelte:window {onkeydown} />

<div class="grid min-w-0 gap-3">
	<Field.Field class="gap-1">
		<Field.Label for="{uid}-title" class="text-muted-foreground text-xs">{t('Title')}</Field.Label>
		<Input id="{uid}-title" value={e.title} maxlength={MAX_TITLE} autofocus oninput={(event) => detail.write({ title: event.currentTarget.value })} />
	</Field.Field>
	<Field.Field class="gap-1">
		<Field.Title class="text-muted-foreground text-xs">{t('Description')}</Field.Title>
		<div class="relative min-w-0 overflow-hidden rounded-md border">
			<!-- It stays while the preview is shown, so that undoing still works. -->
			<div class="max-h-[50vh] overflow-y-auto font-mono text-[13px]" hidden={preview} {@attach mount}></div>
			{#if preview}<div class="min-h-40 p-3"><IssueMarkdown text={e.text} /></div>{/if}
			{#if failed}<Field.Error class="p-3">{t('The editor could not be loaded. Restart FoxTerm.')}</Field.Error>{/if}
		</div>
		<ImageUploads text={e.text} {uploads} sending={detail.saving} onremove={(id) => editor?.replace(withoutImage(e.text, id))} />
	</Field.Field>
	{#if long}<Field.Error>{t('This text is too long.')}</Field.Error>{/if}
	{#if hasSecret(e.text) || hasSecret(e.title)}<Alert.Root role="status"><Alert.Description>{t('Everyone here can read this password or key.')}</Alert.Description></Alert.Root>{/if}
	{#if theirs}
		<Alert.Root>
			<Alert.Title>{t('{name} saved this first', { name: theirs.editor || t('Somebody') })}</Alert.Title>
			<Alert.Description>{t('Compare both, then save again.')}</Alert.Description>
		</Alert.Root>
		{#if theirs.title !== e.title}<p class="text-sm wrap-anywhere">{t('Their title: {title}', { title: theirs.title ?? '' })}</p>{/if}
		<WikiDiff before={theirs.body ?? ''} after={e.text} label={t('Their text, and yours')} />
	{/if}
	<div class="flex flex-wrap items-center gap-2">
		<Button size="sm" disabled={!ready} title="Ctrl+S" onclick={save}>{theirs ? t('Save mine') : t('Save')}</Button>
		{#if theirs}<Button variant="outline" size="sm" onclick={() => detail.useTheirs()}>{t('Use theirs')}</Button>{/if}
		<Button variant="ghost" size="sm" onclick={() => detail.discard()}>{detail.changed ? t('Discard…') : t('Cancel')}</Button>
		<Button variant="ghost" size="icon-sm" class="ml-auto" disabled={preview || detail.saving} aria-label={t('Add image')} title={t('Add image')} onclick={() => void uploads.choose()}><ImageIcon /></Button>
		<Button variant="outline" size="sm" aria-pressed={preview} onclick={() => (preview = !preview)}>{t('Preview')}</Button>
	</div>
</div>
