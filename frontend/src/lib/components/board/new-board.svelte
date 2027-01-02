<script lang="ts">
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { firstColumns, keyFor, MAX_NAME, validKey } from '#lib/domain/board.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { BoardService } from '#lib/infra/backend.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { onclose }: { onclose: () => void } = $props();

	const uid = $props.id();
	let name = $state('');
	/** As long as the user has not written one, it follows from the name. */
	let typed = $state<string>();
	let error = $state('');
	let busy = $state(false);

	const taken = $derived(boards.list.map((b) => b.key));
	const key = $derived(typed ?? keyFor(name, taken));
	const wrong = $derived(taken.includes(key) ? t('Another board has this key.') : typed && !validKey(typed) ? t('Use 2 to 6 letters.') : '');

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		const place = boards.place;
		if (!place || busy) return;
		busy = true;
		error = '';
		try {
			const id = await BoardService.Add(place.account, place.org, { id: '', key, name, columns: firstColumns() });
			await boards.choose(id);
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-sm">
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('New board')}</Dialog.Title>
				<Dialog.Description>{t('Everyone here and the server operator can read boards.')}</Dialog.Description>
			</Dialog.Header>
			<Field.Group class="gap-4">
				<Field.Field>
					<Field.Label for="{uid}-name">{t('Name')}</Field.Label>
					<Input id="{uid}-name" bind:value={name} maxlength={MAX_NAME} required autocomplete="off" />
				</Field.Field>
				<Field.Field data-invalid={!!wrong}>
					<Field.Label for="{uid}-key">{t('Key')}</Field.Label>
					<Input id="{uid}-key" value={key} maxlength={6} required autocomplete="off" spellcheck="false" aria-invalid={!!wrong} aria-describedby="{uid}-help" oninput={(e) => (typed = e.currentTarget.value.toUpperCase())} />
					{#if wrong}<Field.Error id="{uid}-help">{wrong}</Field.Error>{:else}<Field.Description id="{uid}-help">{t('Used for {key}-1, and cannot change later.', { key: key || 'KEY' })}</Field.Description>{/if}
				</Field.Field>
			</Field.Group>
			{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || !name.trim() || !validKey(key) || !!wrong}>{t('Create')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
