<script lang="ts">
	import DownIcon from '@lucide/svelte/icons/arrow-down';
	import UpIcon from '@lucide/svelte/icons/arrow-up';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import XIcon from '@lucide/svelte/icons/x';
	import * as Alert from '#lib/components/ui/alert/index.js';
	import { Button } from '#lib/components/ui/button/index.js';
	import { ButtonGroup } from '#lib/components/ui/button-group/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import * as Select from '#lib/components/ui/select/index.js';
	import * as Tabs from '#lib/components/ui/tabs/index.js';
	import { colorLabel, columnLabel, LABEL_COLORS, MAX_COLUMNS, MAX_NAME, nextColor, type ColumnKind } from '#lib/domain/board.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { BoardService } from '#lib/infra/backend.ts';
	import { boards } from '#lib/state/board.svelte.ts';
	import { cn } from '#lib/utils.js';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let { onclose }: { onclose: () => void } = $props();

	// What the board was when this was opened. If somebody has changed it since, the server refuses to save.
	const board = boards.board!;
	const uid = $props.id();
	let keys = 0;
	const keyed = <T extends object>(item: T) => ({ ...item, n: ++keys });

	let name = $state(board.name);
	let columns = $state((board.columns ?? []).map((c) => keyed({ ...c, limit: c.limit || undefined })));
	let labels = $state((board.labels ?? []).map(keyed));
	/** Where the issues of a removed column go. */
	let moves = $state<Record<string, string>>({});
	let error = $state('');
	let busy = $state(false);

	const kinds = (Object.keys(columnLabel) as ColumnKind[]).map((value) => ({ value, label: t(columnLabel[value]) }));
	const colors = Object.keys(LABEL_COLORS).map((value) => ({ value, label: t(colorLabel[value]) }));
	const removed = $derived((board.columns ?? []).filter((c) => !columns.some((k) => k.id === c.id)));
	const targets = $derived(columns.filter((c) => c.id).map((c) => ({ value: c.id, label: c.name })));
	const inside = (id: string) => boards.all.filter((c) => c.column === id && c.kind !== 'epic').length;
	const problem = $derived(
		!columns.some((c) => c.kind === 'todo') ? t('Add a column of the type To do.') : !columns.some((c) => c.kind === 'done') ? t('Add a column of the type Done.') : removed.some((c) => !targets.some((to) => to.value === moves[c.id])) ? t('Choose where the issues go.') : ''
	);
	const ready = $derived(!busy && boards.writable && !problem && !!name.trim() && columns.every((c) => c.name.trim()) && labels.every((l) => l.name.trim()));

	function swap(at: number, by: number) {
		const [column] = columns.splice(at, 1);
		columns.splice(at + by, 0, column);
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		const place = boards.place;
		if (!place || !ready) return;
		busy = true;
		error = '';
		try {
			await BoardService.Save(place.account, place.org, board.id, {
				tag: '',
				base: board.change,
				name,
				columns: columns.map(({ id, name, kind, limit }) => ({ id, name, kind, limit: limit || 0 })),
				labels: labels.map(({ id, name, color }) => ({ id, name, color })),
				moves: Object.fromEntries(removed.map((c) => [c.id, moves[c.id]]))
			});
			await boards.load();
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet icon(label: string, Icon: typeof XIcon, disabled: boolean, run: () => void)}
	<Button variant="outline" size="icon-sm" aria-label={label} title={label} {disabled} onclick={run}><Icon /></Button>
{/snippet}

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="flex max-h-[90vh] flex-col sm:max-w-xl" aria-describedby={undefined}>
		<form onsubmit={submit} class="flex min-h-0 flex-col gap-4">
			<Dialog.Header><Dialog.Title>{t('Board settings')}</Dialog.Title></Dialog.Header>
			<Tabs.Root value="columns" class="min-h-0 flex-1">
				<Tabs.List>
					<Tabs.Trigger value="general">{t('General')}</Tabs.Trigger>
					<Tabs.Trigger value="columns">{t('Columns')}</Tabs.Trigger>
					<Tabs.Trigger value="labels">{t('Labels')}</Tabs.Trigger>
				</Tabs.List>
				<Tabs.Content value="general" class="grid gap-4 overflow-y-auto p-1">
					<Field.Field>
						<Field.Label for="{uid}-name">{t('Name')}</Field.Label>
						<Input id="{uid}-name" bind:value={name} maxlength={MAX_NAME} required autocomplete="off" />
					</Field.Field>
					<Field.Field>
						<Field.Label for="{uid}-key">{t('Key')}</Field.Label>
						<Input id="{uid}-key" value={board.key} readonly disabled />
					</Field.Field>
					<Button variant="destructive" size="sm" class="justify-self-start" disabled={!boards.writable} onclick={() => boards.askDeleteBoard()}>{t('Delete board…')}</Button>
				</Tabs.Content>
				<Tabs.Content value="columns" class="grid content-start gap-2 overflow-y-auto p-1">
					{#each columns as c, n (c.n)}
						<div class="flex items-center gap-2" role="group" aria-label={c.name || t('New column')}>
							<Input class="h-8 min-w-0 flex-1" bind:value={c.name} maxlength={MAX_NAME} required aria-label={t('Name')} placeholder={t('Name')} />
							<Select.Root type="single" items={kinds} bind:value={c.kind}>
								<Select.Trigger size="sm" class="w-32" aria-label={t('Type')}><Select.Value /></Select.Trigger>
								<Select.Content>{#each kinds as k (k.value)}<Select.Item {...k} />{/each}</Select.Content>
							</Select.Root>
							<Input class="h-8 w-20" type="number" min={1} max={999} bind:value={c.limit} aria-label={t('Limit')} placeholder={t('Limit')} />
							<ButtonGroup>
								{@render icon(t('Move {name} left', { name: c.name }), UpIcon, n === 0, () => swap(n, -1))}
								{@render icon(t('Move {name} right', { name: c.name }), DownIcon, n === columns.length - 1, () => swap(n, 1))}
								{@render icon(t('Remove {name}', { name: c.name }), XIcon, columns.length <= 2, () => columns.splice(n, 1))}
							</ButtonGroup>
						</div>
					{/each}
					{#each removed as c (c.id)}
						<Field.Field orientation="horizontal" class="text-sm">
							<Field.Label for="{uid}-{c.id}" class="min-w-0"><span class="truncate">{tn(inside(c.id), 'Move {count} issue from {name} to', 'Move {count} issues from {name} to', { name: c.name })}</span></Field.Label>
							<Select.Root type="single" items={targets} bind:value={() => moves[c.id] ?? '', (v) => (moves[c.id] = v)}>
								<Select.Trigger id="{uid}-{c.id}" size="sm" class="w-40"><Select.Value placeholder={t('Column')} /></Select.Trigger>
								<Select.Content>{#each targets as to (to.value)}<Select.Item {...to} />{/each}</Select.Content>
							</Select.Root>
						</Field.Field>
					{/each}
					<Button variant="outline" size="sm" class="justify-self-start" disabled={columns.length >= MAX_COLUMNS} onclick={() => columns.push(keyed({ id: '', name: '', kind: 'doing', limit: undefined }))}><PlusIcon /> {t('Add column')}</Button>
				</Tabs.Content>
				<Tabs.Content value="labels" class="grid content-start gap-2 overflow-y-auto p-1">
					{#each labels as l, n (l.n)}
						<div class="flex items-center gap-2" role="group" aria-label={l.name || t('New label')}>
							<Input class="h-8 min-w-0 flex-1" bind:value={l.name} maxlength={MAX_NAME} required aria-label={t('Name')} placeholder={t('Name')} />
							<Select.Root type="single" items={colors} bind:value={l.color}>
								<Select.Trigger size="sm" class="w-32" aria-label={t('Color')}>
									<span class="flex items-center gap-2"><span class={cn('size-2.5 rounded-full', LABEL_COLORS[l.color])}></span>{t(colorLabel[l.color])}</span>
								</Select.Trigger>
								<Select.Content>
									{#each colors as c (c.value)}<Select.Item {...c}>{#snippet children()}<span class={cn('size-2.5 self-center rounded-full', LABEL_COLORS[c.value])}></span>{c.label}{/snippet}</Select.Item>{/each}
								</Select.Content>
							</Select.Root>
							{@render icon(t('Remove {name}', { name: l.name }), XIcon, false, () => labels.splice(n, 1))}
						</div>
					{/each}
					<Button variant="outline" size="sm" class="justify-self-start" disabled={labels.length >= 100} onclick={() => labels.push(keyed({ id: '', name: '', color: nextColor(labels) }))}><PlusIcon /> {t('Add label')}</Button>
				</Tabs.Content>
			</Tabs.Root>
			{#if problem}<p class="text-muted-foreground text-sm" role="status">{problem}</p>{/if}
			{#if error}<Alert.Root variant="destructive"><Alert.Description class="wrap-anywhere">{error}</Alert.Description></Alert.Root>{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={!ready}>{t('Save')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
