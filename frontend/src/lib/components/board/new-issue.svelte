<script lang="ts">
	import { untrack } from 'svelte';
	import IssueFields, { type Values } from '#lib/components/board/issue-fields.svelte';
	import TextArea from '#lib/components/board/text-area.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { MAX_ISSUE_BODY, MAX_TITLE } from '#lib/domain/board.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { NewIssue } from '#lib/domain/types.ts';
	import { BoardService } from '#lib/infra/backend.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { DraftKeeper } from '#lib/state/drafts.ts';
	import { detail } from '#lib/state/issue.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { from, onclose }: { from: { column?: string; epic?: string }; onclose: () => void } = $props();

	const uid = $props.id();
	const { account, org } = boards.place!;
	const board = boards.board!.id;
	const first = boards.columns[0]?.id ?? '';

	// What was not added yet is still there. Where the user has clicked counts more.
	const draft = boards.view?.draft?.issue;
	let title = $state(draft?.title ?? '');
	let body = $state(draft?.body ?? '');
	let values = $state<Values>(
		untrack(() => ({
			kind: from.column === '' ? 'epic' : draft && !(from.column && draft.kind === 'epic') ? draft.kind : 'task',
			column: from.column || draft?.column || first,
			assignee: draft?.assignee ?? '',
			priority: draft?.priority || 'medium',
			points: draft?.points ?? null,
			epic: from.epic ?? draft?.epic ?? '',
			due: draft?.due ?? '',
			labels: draft?.labels ?? []
		}))
	);
	let error = $state('');
	let busy = $state(false);

	const keeper = new DraftKeeper((e) => (error = errorText(e)));

	const issue = (): NewIssue => {
		const epic = values.kind === 'epic';
		const { kind, assignee, priority, due, labels } = $state.snapshot(values);
		return { id: '', kind, title, body, column: epic ? '' : values.column, assignee, priority, points: epic ? null : values.points, epic: epic ? '' : values.epic, labels, due };
	};

	function keep() {
		keeper.later('issue', () =>
			title.trim() || body.trim()
				? BoardService.KeepDraft(account, org, { kind: 'issue', on: board, tag: '', base: 0, title: '', body: '', time: new Date().toISOString(), issue: issue() })
				: BoardService.DropDraft(account, org, 'issue', board)
		);
	}

	$effect(() => () => void keeper.now());

	async function add(open: boolean) {
		if (busy || !title.trim() || !boards.writable) return;
		busy = true;
		error = '';
		try {
			await keeper.now();
			const id = await BoardService.AddIssue(account, org, board, issue());
			await boards.load();
			onclose();
			if (open) await detail.show(id);
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	async function discard() {
		await keeper.forget('issue');
		try {
			await BoardService.DropDraft(account, org, 'issue', board);
			await boards.load();
			onclose();
		} catch (e) {
			error = errorText(e);
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && !busy && onclose()}>
	<Dialog.Content class="flex max-h-[90vh] flex-col sm:max-w-xl" aria-describedby={undefined}>
		<form
			class="flex min-h-0 flex-col gap-4"
			onsubmit={(e) => {
				e.preventDefault();
				void add(false);
			}}
		>
			<Dialog.Header><Dialog.Title>{t('New issue')}</Dialog.Title></Dialog.Header>
			<Field.Group class="-mx-4 min-h-0 w-auto flex-1 gap-4 overflow-y-auto px-4 py-1">
				<Field.Field class="gap-1">
					<Field.Label for="{uid}-title" class="text-muted-foreground text-xs">{t('Title')}</Field.Label>
					<Input id="{uid}-title" bind:value={title} maxlength={MAX_TITLE} required autocomplete="off" disabled={busy} oninput={keep} />
				</Field.Field>
				<IssueFields
					{values}
					fresh
					disabled={busy}
					onchange={(part, value) => {
						Object.assign(values, { [part]: part === 'points' ? (value === '' ? null : Number(value)) : value });
						keep();
					}}
					onlabel={(add, remove) => {
						values.labels = [...values.labels.filter((l) => !remove.includes(l)), ...add];
						keep();
					}}
				/>
				<Field.Field class="gap-1">
					<Field.Label for="{uid}-body" class="text-muted-foreground text-xs">{t('Description')}</Field.Label>
					<TextArea
						id="{uid}-body"
						value={body}
						label={t('Description')}
						max={MAX_ISSUE_BODY}
						rows={6}
						sending={busy}
						oninput={(v) => {
							body = v;
							keep();
						}}
						onsend={() => void add(false)}
					/>
				</Field.Field>
			</Field.Group>
			{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
			<Dialog.Footer>
				{#if title.trim() || body.trim()}<Button variant="ghost" class="sm:mr-auto" disabled={busy} onclick={discard}>{t('Discard')}</Button>{/if}
				<Button variant="outline" disabled={busy || !title.trim() || !boards.writable} onclick={() => void add(true)}>{t('Create and open')}</Button>
				<Button type="submit" disabled={busy || !title.trim() || !boards.writable}>{busy ? t('Creating…') : t('Create')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
