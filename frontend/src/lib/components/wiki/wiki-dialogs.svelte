<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import PageList from '#lib/components/wiki/page-list.svelte';
	import WikiImport from '#lib/components/wiki/wiki-import.svelte';
	import { errorText } from '#lib/domain/errors.ts';
	import { MAX_TITLE, parentsFor } from '#lib/domain/wiki.ts';
	import { wiki } from '#lib/state/wiki.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let title = $state('');
	let error = $state('');
	let busy = $state(false);

	const titleOf = (id: string) => wiki.pages.find((p) => p.id === id)?.title ?? '';

	async function add(e: SubmitEvent) {
		e.preventDefault();
		if (!wiki.adding) return;
		busy = true;
		error = '';
		try {
			await wiki.add(wiki.adding.parent, title);
			close();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	function close() {
		wiki.adding = undefined;
		title = error = '';
	}
</script>

{#if wiki.adding}
	<Dialog.Root open onOpenChange={(open) => !open && close()}>
		<Dialog.Content class="sm:max-w-md">
			<form onsubmit={add} class="grid gap-4">
				<Dialog.Header>
					<Dialog.Title>{t('New page')}</Dialog.Title>
					<Dialog.Description class="wrap-anywhere">
						{wiki.adding.parent ? t('It comes below {title}.', { title: titleOf(wiki.adding.parent) }) : t('It comes at the top of the wiki.')}
					</Dialog.Description>
				</Dialog.Header>
				<Field.Group>
					<Field.Field>
						<Field.Label for="wiki-title">{t('Title')}</Field.Label>
						<Input id="wiki-title" bind:value={title} required maxlength={MAX_TITLE} autocomplete="off" />
					</Field.Field>
					{#if error}<Field.Error>{error}</Field.Error>{/if}
				</Field.Group>
				<Dialog.Footer>
					<Button variant="outline" onclick={close}>{t('Cancel')}</Button>
					<Button type="submit" disabled={busy || !title.trim()}>{t('Create')}</Button>
				</Dialog.Footer>
			</form>
		</Dialog.Content>
	</Dialog.Root>
{/if}

{#if wiki.moving}
	{const id = $derived(wiki.moving)}
	<Dialog.Root open onOpenChange={(open) => !open && (wiki.moving = '')}>
		<Dialog.Content class="sm:max-w-md">
			<Dialog.Header>
				<Dialog.Title class="wrap-anywhere">{t('Move {title}', { title: titleOf(id) })}</Dialog.Title>
				<Dialog.Description>{t('Choose the page that it comes below. The pages below it move too, and links keep working.')}</Dialog.Description>
			</Dialog.Header>
			<PageList
				pages={parentsFor(wiki.pages, id) as { id: string; title: string }[]}
				first={t('At the top')}
				onselect={(parent) => {
					wiki.moving = '';
					void wiki.move(id, { parent, before: '' });
				}}
			/>
		</Dialog.Content>
	</Dialog.Root>
{/if}

{#if wiki.importing}<WikiImport parent={wiki.importing.parent} onclose={() => (wiki.importing = undefined)} />{/if}
