<script lang="ts">
	import EventIcon from '@lucide/svelte/icons/circle-dot';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Marker from '#lib/components/ui/marker/index.js';
	import { Skeleton } from '#lib/components/ui/skeleton/index.js';
	import WikiDiff from '#lib/components/wiki/wiki-diff.svelte';
	import { eventText } from '#lib/domain/board.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { IssueEvent } from '#lib/domain/types.ts';
	import { BoardService } from '#lib/infra/backend.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	/** How many come at once, as on the server. */
	const PAGE = 100;

	let list = $state.raw<IssueEvent[]>();
	let more = $state(false);
	let error = $state('');
	let busy = $state(false);
	/** A version of the text, and the one before it. */
	let shown = $state.raw<{ now: IssueEvent; before?: IssueEvent }>();

	const { account, org } = boards.place!;
	const id = detail.id;
	const who = (e: IssueEvent) => (e.agent ? t('{name}, through {agent}', { name: e.person, agent: e.agent }) : e.person);
	const newest = $derived(shown?.now.revision === detail.open?.issue.revision);

	async function attempt(action: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	async function fetch(before: number) {
		const next = (await BoardService.Events(account, org, id, before)) ?? [];
		list = before ? [...(list ?? []), ...next] : next;
		more = next.length === PAGE;
	}

	async function show(e: IssueEvent) {
		const older = () => list!.find((o) => o.number < e.number && !!o.revision);
		// The one before it can be further back.
		while (e.part !== 'created' && !older() && more) await fetch(list!.at(-1)!.number);
		const last = older();
		const [now, before] = await Promise.all([BoardService.Event(account, org, id, e.number), last && BoardService.Event(account, org, id, last.number)]);
		shown = { now, before };
	}

	// Also after something has changed.
	$effect(() => {
		void detail.open?.issue.change;
		void attempt(() => fetch(0));
	});
</script>

{#if error}<Alert.Root variant="destructive"><Alert.Description class="wrap-anywhere">{error}</Alert.Description></Alert.Root>{/if}
{#if list}
	<ol class="grid gap-3" aria-label={t('History')}>
		{#each list as e (e.number)}
			<li>
				<Marker.Root class="items-start text-xs">
					<Marker.Icon><EventIcon /></Marker.Icon>
					<Marker.Content class="flex-1 wrap-anywhere">
						<span class="text-foreground font-medium">{who(e)}</span> {eventText(e)}
						<time class="block" datetime={e.time as string}>{formatDateTime(e.time as string)}</time>
					</Marker.Content>
					{#if e.revision}<Button variant="ghost" size="xs" disabled={busy} aria-label={t('Show version {number}', { number: e.revision })} onclick={() => attempt(() => show(e))}>{t('Show')}</Button>{/if}
				</Marker.Root>
			</li>
		{/each}
	</ol>
	{#if more}<Button variant="outline" size="sm" class="mt-3" disabled={busy} onclick={() => attempt(() => fetch(list!.at(-1)!.number))}>{t('Show older')}</Button>{/if}
{:else if !error}
	<div class="grid gap-3" role="status" aria-label={t('Loading…')}>{#each [1, 2, 3] as n (n)}<Skeleton class="h-8 w-full" />{/each}</div>
{/if}

{#if shown}
	{const { now, before } = $derived(shown)}
	<Dialog.Root open onOpenChange={(open) => !open && (shown = undefined)}>
		<Dialog.Content class="flex max-h-[85vh] flex-col sm:max-w-2xl">
			<Dialog.Header>
				<Dialog.Title>{t('Version {number}', { number: now.revision ?? 0 })}</Dialog.Title>
				<Dialog.Description>{who(now)} · {formatDateTime(now.time as string)}</Dialog.Description>
			</Dialog.Header>
			<div class="grid min-h-0 flex-1 gap-3 overflow-y-auto">
				<p class="text-sm font-medium wrap-anywhere">{now.title}</p>
				{#if before && before.title !== now.title}<p class="text-muted-foreground text-sm wrap-anywhere">{t('Title before: {title}', { title: before.title ?? '' })}</p>{/if}
				<WikiDiff before={before?.body ?? ''} after={now.body ?? ''} label={t('What changed')} />
			</div>
			<Dialog.Footer>
				<Button variant="outline" onclick={() => (shown = undefined)}>{t('Close')}</Button>
				<Button
					disabled={busy || newest || !boards.writable || !!detail.editing || !!detail.unsaved}
					onclick={() =>
						attempt(async () => {
							await detail.restore(now);
							shown = undefined;
						})}>{t('Restore')}</Button
				>
			</Dialog.Footer>
		</Dialog.Content>
	</Dialog.Root>
{/if}
