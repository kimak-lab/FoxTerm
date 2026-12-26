<script lang="ts" module>
	export interface Question {
		title: string;
		description: string;
		action: string;
		run: () => Promise<unknown>;
	}
</script>

<script lang="ts">
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { errorText } from '#lib/projects.svelte.ts';

	let { question, onclose }: { question: Question; onclose: () => void } = $props();

	let error = $state('');
	let busy = $state(false);

	async function run() {
		busy = true;
		error = '';
		try {
			await question.run();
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
			<AlertDialog.Description>{question.description}</AlertDialog.Description>
		</AlertDialog.Header>
		{#if error}<p class="text-destructive text-sm" role="alert">{error}</p>{/if}
		<AlertDialog.Footer>
			<AlertDialog.Cancel>Cancel</AlertDialog.Cancel>
			<AlertDialog.Action variant="destructive" disabled={busy} onclick={run}>{question.action}</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
