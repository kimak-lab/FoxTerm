<script lang="ts">
	import DeletedIcon from '@lucide/svelte/icons/message-square-x';
	import IssueMarkdown from '#lib/components/board/issue-markdown.svelte';
	import MemberAvatar from '#lib/components/board/member-avatar.svelte';
	import TextArea from '#lib/components/board/text-area.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as InputGroup from '#lib/components/ui/input-group/index.js';
	import * as Marker from '#lib/components/ui/marker/index.js';
	import * as Message from '#lib/components/ui/message/index.js';
	import { MAX_COMMENT } from '#lib/domain/board.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	const comments = $derived(detail.open?.comments ?? []);
</script>

<div class="grid gap-4">
	{#if comments.length}
		<ul class="grid gap-4" aria-label={t('Comments')}>
			{#each comments as c (c.id)}
				<li>
					{#if c.gone}
						<Marker.Root class="text-xs"><Marker.Icon><DeletedIcon /></Marker.Icon><Marker.Content>{c.deletedBy ? t('Comment deleted by {name}', { name: c.deletedBy }) : t('Comment deleted')}</Marker.Content></Marker.Root>
					{:else}
						{const mine = $derived(!!boards.me && c.person === boards.me)}
						{const editing = $derived(detail.changing?.id === c.id)}
						<Message.Root>
							<Message.Avatar class="min-w-6 translate-y-0! self-start bg-transparent"><MemberAvatar id={c.person ?? ''} name={c.author ?? ''} /></Message.Avatar>
							<Message.Content class="gap-1">
								<Message.Header class="flex-wrap gap-x-1.5 px-0">
									<span class="text-foreground">{c.author}</span>
									{#if c.agent}<span>{t('through {agent}', { agent: c.agent })}</span>{/if}
									<time datetime={c.time as string}>{formatDateTime(c.time as string)}</time>
									{#if c.edited}<span title={formatDateTime(c.edited as string)}>{t('edited')}</span>{/if}
								</Message.Header>
								{#if editing}
									<TextArea value={detail.changing!.text} label={t('Edit comment')} max={MAX_COMMENT} sending={detail.sending} oninput={(v) => detail.writeChange(v)} onsend={() => void detail.saveChange()}>
										{#snippet buttons(ok)}
											<InputGroup.Button onclick={() => detail.cancelChange()}>{t('Cancel')}</InputGroup.Button>
											<InputGroup.Button variant="default" disabled={!ok || !boards.writable || !detail.changing?.text.trim()} onclick={() => void detail.saveChange()}>{t('Save')}</InputGroup.Button>
										{/snippet}
									</TextArea>
								{:else}
									<IssueMarkdown text={c.body ?? ''} />
								{/if}
								{#if !editing && (mine || boards.manages)}
									<Message.Footer class="-ml-2 px-0">
										{#if mine}<Button variant="ghost" size="xs" disabled={!boards.writable} aria-label={t('Edit comment')} onclick={() => detail.editComment(c.id, c.body ?? '')}>{t('Edit')}</Button>{/if}
										<Button variant="ghost" size="xs" disabled={!boards.writable} aria-label={t('Delete comment by {name}', { name: c.author ?? '' })} onclick={() => detail.askDeleteComment(c.id)}>{t('Delete…')}</Button>
									</Message.Footer>
								{/if}
							</Message.Content>
						</Message.Root>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
	<TextArea value={detail.comment} label={t('Write a comment')} max={MAX_COMMENT} sending={detail.sending} oninput={(v) => detail.writeComment(v)} onsend={() => boards.writable && void detail.send()}>
		{#snippet buttons(ok)}
			<InputGroup.Button variant="default" title="Ctrl+Enter" disabled={!ok || !boards.writable || !detail.comment.trim()} onclick={() => void detail.send()}>{detail.sending ? t('Sending…') : t('Comment')}</InputGroup.Button>
		{/snippet}
	</TextArea>
</div>
