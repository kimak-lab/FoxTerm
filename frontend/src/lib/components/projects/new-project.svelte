<script lang="ts">
	import { SessionService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import FolderPicker from '#lib/components/projects/folder-picker.svelte';
	import { errorText } from '#lib/domain/errors.ts';
	import type { Computer, Project } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** The other computer to create the project on. */
		computer?: Computer;
		onclose: () => void;
		oncreated: (project: Project) => void;
	}

	let { computer, onclose, oncreated }: Props = $props();

	let name = $state('');
	let path = $state('');
	let error = $state('');
	let busy = $state(false);
	/** Whether the user is choosing a folder of another computer. */
	let picking = $state(false);

	async function pick() {
		if (computer) {
			picking = true;
			return;
		}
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
			const project = await SessionService.CreateProject(computer?.id ?? '', name, path.trim());
			onclose();
			oncreated(project);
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
				<Dialog.Title>{computer ? t('New project on {computer}', { computer: computer.name }) : t('New project')}</Dialog.Title>
				<Dialog.Description>{t('A project is one folder, no matter how many repos are inside it.')}</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="path">{t('Folder')}</Field.Label>
					<div class="flex gap-2">
						<Input id="path" bind:value={path} required spellcheck="false" placeholder={computer ? t('Full path of the folder on {computer}', { computer: computer.name }) : t('Full path of the folder')} />
						<Button variant="outline" onclick={pick}>{t('Choose…')}</Button>
					</div>
				</Field.Field>
				<Field.Field>
					<Field.Label for="name">{t('Name (optional)')}</Field.Label>
					<Input
						id="name"
						bind:value={name}
						maxlength={32}
						pattern="[a-z0-9][a-z0-9\-]*"
						title={t('Lowercase letters, digits, and hyphens')}
						spellcheck="false"
						placeholder={t('From the folder name')}
					/>
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy}>{t('Create project')}</Button>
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
