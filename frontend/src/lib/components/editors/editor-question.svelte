<script lang="ts">
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import type { EditorQuestion } from '#lib/domain/types.ts';
	import { RemoteComputersService } from '#lib/infra/backend.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { formatTime, t } from '#lib/domain/i18n/index.ts';

	let { question }: { question: EditorQuestion } = $props();

	const computer = $derived(projects.computers.find((c) => c.id === question.computer)?.name ?? t('another computer'));
	const until = $derived(formatTime(question.until));

	// The dialog comes by itself, so a click that was meant for something else must not count.
	const LOOK_FIRST = 1000;
	let looked = $state(false);
	$effect(() => {
		const timer = setTimeout(() => (looked = true), LOOK_FIRST);
		return () => clearTimeout(timer);
	});

	// The app then says that the question is gone, which closes this.
	const answer = (ok: boolean) => shell.attempt(() => RemoteComputersService.AnswerEditor(question.id, ok));
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && void answer(false)}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title class="wrap-anywhere">{t('Let {editor} connect to {computer}?', { editor: question.editor, computer })}</AlertDialog.Title>
			<AlertDialog.Description class="wrap-anywhere">
				{t(
					'A program that looks like {editor} wants to run commands on {computer}, and you have not just opened a project from FoxTerm. It can be your editor that connects again, or an agent. Refuse it if you did not expect it.',
					{ editor: question.editor, computer }
				)}
			</AlertDialog.Description>
		</AlertDialog.Header>
		<dl class="bg-muted/50 grid gap-1 rounded-md border p-3 text-xs">
			<dt class="font-medium">{t('Started by')}</dt>
			<dd class="text-muted-foreground font-mono wrap-anywhere">{question.programs || t('Not known')}</dd>
		</dl>
		<p class="text-muted-foreground text-xs">{t('Without an answer, it is refused at {time}.', { time: until })}</p>
		<AlertDialog.Footer>
			<AlertDialog.Cancel>{t('Refuse')}</AlertDialog.Cancel>
			<AlertDialog.Action variant="destructive" disabled={!looked} onclick={() => answer(true)}>{t('Let it connect')}</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
