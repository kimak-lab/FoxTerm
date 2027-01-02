<script lang="ts">
	import FailedIcon from '@lucide/svelte/icons/image-off';
	import RetryIcon from '@lucide/svelte/icons/rotate-cw';
	import XIcon from '@lucide/svelte/icons/x';
	import * as Attachment from '#lib/components/ui/attachment/index.js';
	import { Spinner } from '#lib/components/ui/spinner/index.js';
	import { imagesIn } from '#lib/domain/board.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import type { Uploads } from '#lib/state/uploads.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t } from '#lib/domain/i18n/index.ts';

	/** The images of a text that is being written. */
	let { text, uploads, sending = false, onremove, class: className }: { text: string; uploads: Uploads; sending?: boolean; onremove: (id: string) => void; class?: string } = $props();

	const images = $derived(imagesIn(text));
</script>

{#if images.length || uploads.list.length}
	<Attachment.Group role="group" class={cn('w-full', className)} aria-label={t('Images')}>
		{#each images as i (i.id)}
			<Attachment.Root size="sm" state={sending ? 'uploading' : 'done'}>
				<Attachment.Media variant="image">
					{#await detail.image(i.id)}<Spinner aria-label={t('Loading…')} />{:then src}<img {src} alt="" />{:catch}<FailedIcon />{/await}
				</Attachment.Media>
				<Attachment.Content>
					<Attachment.Title>{i.name || t('Image')}</Attachment.Title>
					{#if sending}<Attachment.Description>{t('Sending…')}</Attachment.Description>{/if}
				</Attachment.Content>
				<Attachment.Actions>
					{#if sending}<Spinner aria-label={t('Loading…')} />{:else}<Attachment.Action aria-label={t('Remove {name}', { name: i.name || t('Image') })} title={t('Remove')} onclick={() => onremove(i.id)}><XIcon /></Attachment.Action>{/if}
				</Attachment.Actions>
			</Attachment.Root>
		{/each}
		{#each uploads.list as u (u.key)}
			<Attachment.Root size="sm" state={u.error ? 'error' : 'processing'} role={u.error ? 'alert' : 'status'}>
				<Attachment.Media>{#if u.error}<FailedIcon />{:else}<Spinner aria-label={t('Loading…')} />{/if}</Attachment.Media>
				<Attachment.Content>
					<Attachment.Title>{u.name}</Attachment.Title>
					<Attachment.Description class="whitespace-normal">{u.error || t('Preparing…')}</Attachment.Description>
				</Attachment.Content>
				{#if u.error}
					<Attachment.Actions>
						<Attachment.Action aria-label={t('Try again')} title={t('Try again')} onclick={() => u.retry?.()}><RetryIcon /></Attachment.Action>
						<Attachment.Action aria-label={t('Dismiss')} title={t('Dismiss')} onclick={() => uploads.dismiss(u.key)}><XIcon /></Attachment.Action>
					</Attachment.Actions>
				{/if}
			</Attachment.Root>
		{/each}
	</Attachment.Group>
{/if}
