<script lang="ts">
	import { SessionService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import type { Project } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { project, onclose }: { project: Project; onclose: () => void } = $props();

	// The dialog is only open for one project, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const before = project.name;
	let name = $state(before);
	let error = $state('');
	let busy = $state(false);
	/** The other computer that has the project, if it is not this one. */
	const computer = $derived(projects.computerOf(project.id)?.name);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await SessionService.RenameProject(project.id, name);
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
					{computer !== undefined ? t('Rename project {project} on {computer}', { project: before, computer }) : t('Rename project {project}', { project: before })}
				</Dialog.Title>
				<Dialog.Description class="wrap-anywhere">
					{const parts = $derived(
						(computer !== undefined
							? t('Agents on {computer} use this name over MCP: {before} becomes {after}. Running terminals keep running.', { computer })
							: t('Agents use this name over MCP: {before} becomes {after}. Running terminals keep running.')
						).split(/\{before\}|\{after\}/)
					)}
					{parts[0]}<code class="font-mono">{before}/…</code>{parts[1]}<code class="font-mono">{name || '…'}/…</code>{parts[2]}
				</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="name">{t('Name')}</Field.Label>
					<Input
						id="name"
						bind:value={name}
						required
						maxlength={32}
						pattern="[a-z0-9][a-z0-9\-]*"
						title={t('Lowercase letters, digits, and hyphens')}
						spellcheck="false"
						onfocus={(e) => e.currentTarget.select()}
					/>
				</Field.Field>
				{#if error}<Field.Error>{error}</Field.Error>{/if}
			</Field.Group>
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{t('Cancel')}</Button>
				<Button type="submit" disabled={busy || name === before}>{t('Rename')}</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
