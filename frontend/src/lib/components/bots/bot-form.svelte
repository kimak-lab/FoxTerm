<script lang="ts">
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import CheckIcon from '@lucide/svelte/icons/check';
	import { RadioGroup as Radio } from 'bits-ui';
	import { tick } from 'svelte';
	import BotAvatar, { colors } from '#lib/components/bots/bot-avatar.svelte';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import Picker from '#lib/components/common/picker.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as RadioGroup from '#lib/components/ui/radio-group/index.js';
	import { Textarea } from '#lib/components/ui/textarea/index.js';
	import * as ToggleGroup from '#lib/components/ui/toggle-group/index.js';
	import { COLORS, examples, finishName, freeName, modes, NAME_LENGTH, tidyName } from '#lib/domain/bots.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { BotProfile, BotView } from '#lib/domain/types.ts';
	import { Kind } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { models } from '#lib/state/catalog.svelte.ts';
	import { agents } from '#lib/state/labels.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** The bot to change, or none for a new one. */
		bot?: BotView;
		/** What the form of a new one has at first. */
		start?: Partial<BotProfile>;
		onclose: () => void;
	}

	let { bot, start, onclose }: Props = $props();

	const preset = settings.current.kind === Kind.Codex ? Kind.Codex : Kind.Claude;
	const modelOf = (kind: string) => (kind === Kind.Codex ? settings.current.codex : settings.current.claude)?.model ?? '';

	// The form is for the bot as it was when the user opened it.
	// svelte-ignore state_referenced_locally
	const first = bot ?? start ?? {};
	const others = bots.list.filter((b) => b.id !== (first as BotView).id).map((b) => b.name);
	let name = $state(first.name ? ('id' in first ? first.name : freeName(first.name, others)) : '');
	let color = $state<string>(first.color ?? COLORS[bots.list.length % COLORS.length]);
	let role = $state(first.role ?? '');
	let kind = $state<string>(first.kind ?? preset);
	let model = $state(first.model ?? modelOf(first.kind ?? preset));
	let mode = $state(first.mode ?? 'manual');
	let error = $state('');
	let busy = $state(false);

	const cli = $derived(agents[kind as Kind]?.label ?? '');

	function choose(next: string) {
		if (!next || next === kind) return;
		kind = next;
		// Models differ per CLI.
		model = modelOf(next);
	}

	async function typed(e: Event & { currentTarget: HTMLInputElement }) {
		const input = e.currentTarget;
		// The letters of an input method are not done yet.
		if (e instanceof InputEvent && e.isComposing) return;
		const at = tidyName(input.value.slice(0, input.selectionStart ?? input.value.length)).length;
		const tidy = tidyName(input.value);
		name = tidy;
		if (input.value === tidy) return;
		input.value = tidy;
		await tick();
		input.setSelectionRange(at, at);
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			name = finishName(name);
			await bots.save({ name, color, role, kind: kind as Kind, model, mode }, bot);
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<!-- The buttons stay in sight in a low window. -->
	<Dialog.Content class="flex max-h-[90vh] flex-col sm:max-w-lg">
		<form onsubmit={submit} class="flex min-h-0 flex-col gap-4">
			<Dialog.Header>
				<Dialog.Title>{bot ? t('Edit {name}', { name: bot.name }) : t('New bot')}</Dialog.Title>
				<Dialog.Description>{t('A bot keeps its name and role. You talk to it in a chat, in any of your projects.')}</Dialog.Description>
			</Dialog.Header>
			<Field.Group class="-mx-4 min-h-0 w-auto flex-1 gap-5 overflow-y-auto px-4 py-1">
				<Field.Field>
					<Field.Label for="bot-name">{t('Name')}</Field.Label>
					<div class="flex items-center gap-3">
						<BotAvatar {name} {color} class="size-9" />
						<Input id="bot-name" value={name} oninput={typed} oncompositionend={typed} maxlength={NAME_LENGTH * 2} required spellcheck="false" autocomplete="off" placeholder={examples()[0].name} />
					</div>
					<Radio.Root class="flex flex-wrap gap-2 pl-12" aria-label={t('Color')} orientation="horizontal" bind:value={color}>
						{#each COLORS as c (c)}
							<Radio.Item value={c} aria-label={t(c)} title={t(c)} class="focus-visible:ring-ring flex size-6 items-center justify-center rounded-full text-white outline-hidden focus-visible:ring-2 focus-visible:ring-offset-2 {colors[c]}">
								{#if c === color}<CheckIcon class="size-3.5" />{/if}
							</Radio.Item>
						{/each}
					</Radio.Root>
				</Field.Field>
				<Field.Field>
					<Field.Label for="bot-role">{t('Role')}</Field.Label>
					<Textarea id="bot-role" bind:value={role} maxlength={8000} rows={4} class="max-h-60" aria-describedby="bot-role-help" />
					<Field.Description id="bot-role-help">{t('What it should do, and how. It applies to every chat.')}</Field.Description>
				</Field.Field>
				<Field.Field>
					<Field.Title>{t('Runs on')}</Field.Title>
					<ToggleGroup.Root type="single" variant="outline" aria-label={t('Runs on')} disabled={!!bot} bind:value={() => kind, choose}>
						{#each Object.entries(agents) as [value, agent] (value)}
							<ToggleGroup.Item {value}><KindIcon kind={value as Kind} /> {agent.label}</ToggleGroup.Item>
						{/each}
					</ToggleGroup.Root>
					{#if bot}<Field.Description>{t('This cannot change, because its conversations cannot move to another AI CLI.')}</Field.Description>{/if}
				</Field.Field>
				<Field.Field>
					<Field.Title>{t('Permission')}</Field.Title>
					<RadioGroup.Root bind:value={mode} aria-label={t('Permission')} aria-describedby="bot-mode-help">
						{#each modes(kind) as m (m.value)}
							<div class="flex items-start gap-2.5">
								<RadioGroup.Item value={m.value} id="bot-mode-{m.value}" class="mt-0.5" aria-describedby="bot-mode-{m.value}-help" />
								<div class="min-w-0">
									<label for="bot-mode-{m.value}" class="text-sm">{m.label}</label>
									<p id="bot-mode-{m.value}-help" class="text-muted-foreground text-xs">{m.help}</p>
								</div>
							</div>
						{/each}
					</RadioGroup.Root>
					<Field.Description id="bot-mode-help" class="text-xs">{t('Only this decides what the bot may do. The role does not. What you always allow in your own settings of {cli} is not asked for either.', { cli })}</Field.Description>
				</Field.Field>
				<Collapsible.Root open={!!bot?.model}>
					<Collapsible.Trigger class="group/more text-muted-foreground hover:text-foreground focus-visible:ring-ring flex items-center gap-1 rounded-sm text-sm outline-hidden focus-visible:ring-2">
						<ChevronIcon class="size-4 transition-transform group-data-[state=open]/more:rotate-90" />
						{t('More options')}
					</Collapsible.Trigger>
					<Collapsible.Content class="pt-3">
						<Field.Field>
							<Field.Label for="bot-model">{t('Model')}</Field.Label>
							{#key kind}
								<Picker
									id="bot-model"
									catalog={kind === Kind.Codex ? models.codex : models.claude}
									value={model}
									defaultLabel={t('{name} default', { name: cli })}
									searchLabel={t('Search models…')}
									onselect={(next) => (model = next)}
								/>
							{/key}
						</Field.Field>
					</Collapsible.Content>
				</Collapsible.Root>
				{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || !name}>{bot ? t('Save') : t('Create bot')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
