<script lang="ts">
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { Checkbox } from '#lib/components/ui/checkbox/index.js';
	import { Label } from '#lib/components/ui/label/index.js';
	import type { Question } from '#lib/domain/question.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { question, onclose }: { question: Question; onclose: () => void } = $props();

	const uid = $props.id();
	// svelte-ignore state_referenced_locally
	let error = $state(question.problem ?? '');
	let busy = $state(false);
	let checked = $state(false);

	async function run() {
		busy = true;
		error = '';
		try {
			await question.run(checked);
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && onclose()}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<!-- A name in it can be long, without a space. -->
			<AlertDialog.Title class="wrap-anywhere">{question.title}</AlertDialog.Title>
			<AlertDialog.Description class="wrap-anywhere">{question.description}</AlertDialog.Description>
		</AlertDialog.Header>
		{#if question.details?.length}
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<div class="bg-muted/50 grid max-h-[40vh] min-w-0 gap-3 overflow-y-auto rounded-md border p-3 text-xs" role="region" aria-label={t('Details')} tabindex="0">
				{#each question.details as detail (detail.label)}
					<div class="min-w-0">
						<h3 class="font-medium">{detail.label} ({detail.count})</h3>
						<ul class="text-muted-foreground font-mono">
							{#each detail.names as name, i (i)}
								<li class="wrap-anywhere">{name}</li>
							{/each}
						</ul>
						{#if detail.count > detail.names.length}<p class="text-muted-foreground">{t('and {count} more', { count: detail.count - detail.names.length })}</p>{/if}
					</div>
				{/each}
			</div>
		{/if}
		{#if question.option}
			<div class="flex items-center gap-2">
				<Checkbox id="{uid}-option" bind:checked />
				<Label for="{uid}-option">{question.option}</Label>
			</div>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<AlertDialog.Footer>
			<AlertDialog.Cancel>{question.cancel ?? t('Cancel')}</AlertDialog.Cancel>
			<AlertDialog.Action variant="destructive" disabled={busy || question.blocked} onclick={run}>{question.action}</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
