<script lang="ts">
	import type { Snippet } from 'svelte';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		id: string;
		label: string;
		description?: string;
		placeholder?: string;
		value: string | number;
		/** Called when the user is done typing. If it fails, the text stays so that it can be corrected. */
		onsave: (value: string) => Promise<unknown>;
		numeric?: boolean;
		class?: string;
		/** Shown next to the input. */
		children?: Snippet;
	}

	let { id, label, description, placeholder, value, onsave, numeric = false, class: className, children }: Props = $props();

	// Follows the saved value, except while the user changes it.
	let draft = $derived(String(value));
	let error = $state('');

	async function save() {
		const text = draft.trim();
		error = '';
		if (text === String(value)) {
			draft = text;
			return;
		}
		if (numeric && !/^\d+$/.test(text)) {
			error = t('Enter a whole number.');
			return;
		}
		try {
			await onsave(text);
		} catch (e) {
			error = errorText(e);
		}
	}
</script>

<Field.Field data-invalid={!!error}>
	<Field.Label for={id}>{label}</Field.Label>
	<div class="flex gap-2">
		<Input
			{id}
			class={className}
			bind:value={draft}
			onchange={save}
			{placeholder}
			inputmode={numeric ? 'numeric' : undefined}
			spellcheck="false"
			autocomplete="off"
			aria-invalid={!!error}
			aria-describedby={error ? `${id}-error` : description ? `${id}-description` : undefined}
		/>
		{@render children?.()}
	</div>
	{#if error}<Field.Error id="{id}-error">{error}</Field.Error>
	{:else if description}<Field.Description id="{id}-description">{description}</Field.Description>{/if}
</Field.Field>
