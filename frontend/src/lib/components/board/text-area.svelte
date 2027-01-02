<script lang="ts">
	import ImageIcon from '@lucide/svelte/icons/image-plus';
	import type { Snippet } from 'svelte';
	import ImageUploads from '#lib/components/board/image-uploads.svelte';
	import * as Field from '#lib/components/ui/field/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import { withoutImage } from '#lib/domain/board.ts';
	import { hasSecret } from '#lib/domain/wiki.ts';
	import { Uploads } from '#lib/state/uploads.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		id?: string;
		value: string;
		label: string;
		/** In bytes. */
		max: number;
		oninput: (value: string) => void;
		/** Ctrl+Enter. */
		onsend?: () => void;
		sending?: boolean;
		rows?: number;
		/** The buttons at the end. ok is false while the text cannot be sent. */
		buttons?: Snippet<[ok: boolean]>;
	}

	let { id, value, label, max, oninput, onsend, sending = false, rows = 3, buttons }: Props = $props();

	let area = $state<HTMLTextAreaElement | null>(null);

	const uploads = new Uploads((text) => {
		const [from, to] = [area?.selectionStart ?? value.length, area?.selectionEnd ?? value.length];
		oninput(value.slice(0, from) + text + value.slice(to));
		area?.focus();
	});
	const long = $derived(new TextEncoder().encode(value).length > max);
	const ok = $derived(!sending && !long && !uploads.busy);
</script>

<div class="grid min-w-0 gap-1.5">
	<InputGroup.Root>
		<InputGroup.Textarea
			bind:ref={area}
			{id}
			{value}
			{rows}
			aria-label={label}
			placeholder={label}
			aria-invalid={long}
			readonly={sending}
			class="max-h-80"
			oninput={(e: Event & { currentTarget: HTMLTextAreaElement }) => oninput(e.currentTarget.value)}
			onpaste={(e: ClipboardEvent) => uploads.paste(e)}
			onkeydown={(e: KeyboardEvent) => {
				if (e.key !== 'Enter' || !(e.ctrlKey || e.metaKey) || e.isComposing) return;
				e.preventDefault();
				if (ok) onsend?.();
			}}
		/>
		<InputGroup.Addon align="block-end">
			<InputGroup.Button size="icon-xs" disabled={sending} aria-label={t('Add image')} title={t('Add image')} onclick={() => void uploads.choose()}><ImageIcon /></InputGroup.Button>
			<span class="ml-auto flex items-center gap-1">{@render buttons?.(ok)}</span>
		</InputGroup.Addon>
	</InputGroup.Root>
	<ImageUploads text={value} {uploads} {sending} onremove={(image) => oninput(withoutImage(value, image))} />
	{#if long}<Field.Error>{t('This text is too long.')}</Field.Error>{/if}
	{#if hasSecret(value)}<Field.Description role="status">{t('Everyone here can read this password or key.')}</Field.Description>{/if}
</div>
