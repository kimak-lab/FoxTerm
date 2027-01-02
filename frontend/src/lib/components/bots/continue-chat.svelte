<script lang="ts">
	import LaptopIcon from '@lucide/svelte/icons/laptop';
	import WarningIcon from '@lucide/svelte/icons/triangle-alert';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Item from '#lib/components/ui/item/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import { differences, failureText } from '#lib/domain/bots.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { BotChat, BotComparison, BotView } from '#lib/domain/types.ts';
	import { BotService, type Kind } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { agents } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** A chat that another computer holds, and how the user goes on with it here. */
	let { bot, chat }: { bot: BotView; chat: BotChat } = $props();

	const uid = $props.id();
	// The user can choose another one than FoxTerm suggests.
	// svelte-ignore state_referenced_locally
	let place = $state(chat.suggest);
	let looked = $state.raw<BotComparison>();
	let error = $state('');
	let going = $state(false);
	/** Whether the other computer does not answer, so that the user has to decide. */
	let silent = $state(false);

	const places = $derived(projects.local.map((p) => ({ value: p.id, label: p.name })));
	const computer = $derived(chat.computer || t('another computer'));
	const cli = $derived(agents[bot.kind as Kind]?.label ?? '');
	const notInstalled = $derived(failureText('missing', cli));
	const ready = $derived(!going && !!looked && !looked.missing && (!chat.project || !!place));

	$effect(() => {
		const [id, project] = [chat.id, place];
		// What the other computer has done since counts too.
		void chat.updated;
		let current = true;
		BotService.Compare(id, project).then(
			(c) => current && ((looked = c), (error = '')),
			(e) => current && ((looked = undefined), (error = errorText(e)))
		);
		return () => (current = false);
	});

	async function go() {
		if (!ready) return;
		going = true;
		error = '';
		try {
			const state: string = await BotService.Continue(chat.id, place, silent);
			if (state === 'busy') error = t('{name} still works in this chat on {computer}. Wait until it is done, or stop it there.', { name: bot.name, computer });
			silent = state === 'silent';
			if (state === 'here') setTimeout(() => document.querySelector<HTMLElement>('[data-bot-message]')?.focus());
		} catch (e) {
			error = errorText(e);
		}
		going = false;
	}
</script>

<Item.Root variant="muted" size="sm" role="group" aria-label={t('This chat is on {computer}', { computer })}>
	<Item.Media variant="icon" class="self-start"><LaptopIcon /></Item.Media>
	<Item.Content class="min-w-60 gap-2">
		<p class="font-medium wrap-anywhere">{chat.busy ? t('{name} works in this chat on {computer}', { name: bot.name, computer }) : t('This chat is on {computer}', { computer })}</p>
		{#if looked?.missing}
			<p class="text-muted-foreground">{notInstalled}</p>
		{:else if chat.project}
			<div class="flex flex-wrap items-center gap-2">
				<label class="text-muted-foreground" for="{uid}-place">{t('The project {project} is here:', { project: chat.project })}</label>
				<Select.Root type="single" items={places} bind:value={place}>
					<Select.Trigger id="{uid}-place" size="sm" class="max-w-60 min-w-0"><Select.Value placeholder={t('Choose a project')} /></Select.Trigger>
					<Select.Content>
						{#each places as item (item.value)}<Select.Item {...item} />{/each}
					</Select.Content>
				</Select.Root>
			</div>
			{#if !places.length}<p class="text-muted-foreground">{t('There is no project on this computer yet. Add its folder first.')}</p>{/if}
		{:else}
			<p class="text-muted-foreground">{t('It has no project. Files that {name} has made in its own folder stay there.', { name: bot.name })}</p>
		{/if}
		{#if looked && (place || !chat.project)}
			{#each differences(looked, computer) as text (text)}
				<p class="flex gap-1.5 text-amber-700 dark:text-amber-400"><WarningIcon class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" /> <span class="wrap-anywhere">{text}</span></p>
			{/each}
		{/if}
		{#if silent}<p role="alert">{t('{name} was working when {computer} was last heard of. If you go on here, what it has done since becomes a chat of its own.', { name: bot.name, computer })}</p>{/if}
		{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
	</Item.Content>
	<Item.Actions class="self-start">
		<Button size="sm" disabled={!ready} onclick={go}>{silent ? t('Continue here anyway') : t('Continue here')}</Button>
	</Item.Actions>
</Item.Root>
<p class="sr-only" aria-live="polite">{bots.chat?.id === chat.id && going ? t('Loading…') : ''}</p>
