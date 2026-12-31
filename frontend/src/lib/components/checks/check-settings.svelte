<script lang="ts">
	import { CheckService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import type { Project } from '#lib/domain/types.ts';
	import { checks } from '#lib/state/checks.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const before = checks.settings(project.id);
	let command = $state(before?.command ?? '');
	let minutes = $state(before?.minutes ?? 5);
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await CheckService.Save(project.id, { command, minutes });
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-lg">
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('Check of project {project}', { project: project.name })}</Dialog.Title>
				<Dialog.Description>
					{t('A command that tells whether the work is good, such as the one that runs the tests. It passes if it exits with 0. You start it in the header of a session, and it runs in the folder of that session.')}
				</Dialog.Description>
			</Dialog.Header>
			<p class="rounded-md bg-amber-500/10 px-3 py-2 text-xs">
				{t('It runs with all your rights, outside the sandbox of the agent, and so does the code that the agent has written.')}
			</p>
			<Field.Group>
				<Field.Field>
					<Field.Label for="check-command">{t('Command|check')}</Field.Label>
					<Input id="check-command" class="font-mono" bind:value={command} maxlength={4000} placeholder="npm test" spellcheck="false" autocomplete="off" aria-describedby="check-hint" />
					<Field.Description id="check-hint">{t('One line. A quick command is best. Leave it empty to have no check.')}</Field.Description>
				</Field.Field>
				<Field.Field>
					<Field.Label for="check-minutes">{t('Minutes until it is ended')}</Field.Label>
					<Input id="check-minutes" class="w-24" type="number" min={1} max={60} step={1} required bind:value={minutes} />
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || (command.trim() === (before?.command ?? '') && minutes === (before?.minutes ?? 5))}>{t('Save')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
