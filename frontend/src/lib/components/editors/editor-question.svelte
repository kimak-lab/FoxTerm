<script lang="ts">
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import type { EditorQuestion } from '#lib/domain/types.ts';
	import { RemoteComputersService } from '#lib/infra/backend.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';

	let { question }: { question: EditorQuestion } = $props();

	const computer = $derived(projects.computers.find((c) => c.id === question.computer)?.name ?? 'another computer');
	const until = $derived(new Date(question.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }));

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
			<AlertDialog.Title class="wrap-anywhere">Let {question.editor} connect to {computer}?</AlertDialog.Title>
			<AlertDialog.Description class="wrap-anywhere">
				A program that looks like {question.editor} wants to run commands on {computer}, and you have not just opened a project from FoxTerm. It can be your editor
				that connects again, or an agent. Refuse it if you did not expect it.
			</AlertDialog.Description>
		</AlertDialog.Header>
		<dl class="bg-muted/50 grid gap-1 rounded-md border p-3 text-xs">
			<dt class="font-medium">Started by</dt>
			<dd class="text-muted-foreground font-mono wrap-anywhere">{question.programs || 'Not known'}</dd>
		</dl>
		<p class="text-muted-foreground text-xs">Without an answer, it is refused at {until}.</p>
		<AlertDialog.Footer>
			<AlertDialog.Cancel>Refuse</AlertDialog.Cancel>
			<AlertDialog.Action variant="destructive" disabled={!looked} onclick={() => answer(true)}>Let it connect</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
