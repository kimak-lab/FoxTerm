<script lang="ts">
	import { SessionService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import FolderPicker from '#lib/components/projects/folder-picker.svelte';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import type { Project } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const before = project.path;
	let path = $state(before);
	const computer = $derived(projects.computerOf(project.id));
	let error = $state('');
	let busy = $state(false);
	/** Whether the user is choosing a folder of another computer. */
	let picking = $state(false);

	async function pick() {
		if (computer) {
			picking = true;
			return;
		}
		error = '';
		try {
			path = (await SessionService.PickFolder(path)) || path;
		} catch (e) {
			error = errorText(e);
		}
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await SessionService.ChangeProjectFolder(project.id, path.trim());
			onclose();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md">
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>
					{computer
						? t('Change folder of {project} on {computer}', { project: project.name, computer: computer.name })
						: t('Change folder of {project}', { project: project.name })}
				</Dialog.Title>
				<Dialog.Description>
					{t('No files are moved. If the current folder no longer exists, its terminals move to the new one when reopened. Otherwise they keep their folder.')}
				</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="path">{t('Folder')}</Field.Label>
					<div class="flex gap-2">
						<Input id="path" bind:value={path} required spellcheck="false" />
						<Button variant="outline" onclick={pick}>{t('Choose…')}</Button>
					</div>
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || path.trim() === before}>{t('Change folder')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>

{#if picking && computer}
	<FolderPicker
		{computer}
		path={path.trim()}
		onclose={() => (picking = false)}
		onchoose={(chosen) => {
			path = chosen;
			picking = false;
		}}
	/>
{/if}
