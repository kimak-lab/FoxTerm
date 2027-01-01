<script lang="ts">
	import { WikiService } from '#lib/infra/backend.ts';
	import type { WikiQuestion } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { hasSecret } from '#lib/domain/wiki.ts';
	import WikiDiff from './wiki-diff.svelte';
	import { t } from '#lib/domain/i18n/index.ts';

	let { question: q, onclose }: { question: WikiQuestion; onclose: () => void } = $props();

	let error = $state('');
	let busy = $state(false);
	// svelte-ignore state_referenced_locally
	const text = WikiService.Question(q.id);
	const path = $derived([...(q.above ?? []), q.title].join(' / '));

	async function answer(agree: boolean) {
		busy = true;
		error = '';
		try {
			await WikiService.Answer(q.id, agree);
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="flex max-h-[85vh] flex-col sm:max-w-3xl">
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{q.new ? t('Add this page to the wiki of {organization}?', { organization: q.organization }) : t('Change this page in the wiki of {organization}?', { organization: q.organization })}</Dialog.Title>
			<Dialog.Description class="wrap-anywhere">
				{q.bot ? t('The bot {bot} asks for it, with {agent}.', { bot: q.bot, agent: q.agent }) : q.session ? t('{agent} asks for it, in the session {session}.', { agent: q.agent, session: q.session }) : t('{agent} asks for it, from outside of FoxTerm.', { agent: q.agent })}
				{t('Everybody in the organization can read what you save.')}
			</Dialog.Description>
		</Dialog.Header>
		<p class="text-sm font-medium wrap-anywhere">{path}</p>
		{#await text}
			<p class="text-muted-foreground text-sm" role="status">{t('Loading…')}</p>
		{:then { before, after }}
			{#if hasSecret(after) && !hasSecret(before)}
				<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm">{t('This looks like it has a password or a key in it. Everybody in the organization and whoever runs the server can read it, also later in the history.')}</p>
			{/if}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="min-h-0 flex-1 overflow-y-auto" role="region" aria-label={t('What is different')} tabindex="0">
				<WikiDiff {before} {after} label={t('What is different')} />
			</div>
			{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
			<Dialog.Footer>
				<Button variant="outline" disabled={busy} onclick={() => answer(false)}>{t('Decline')}</Button>
				<Button disabled={busy} onclick={() => answer(true)}>{q.new ? t('Add page') : t('Save change')}</Button>
			</Dialog.Footer>
		{:catch e}
			<p class="text-destructive text-sm wrap-anywhere" role="alert">{errorText(e)}</p>
		{/await}
	</Dialog.Content>
</Dialog.Root>
