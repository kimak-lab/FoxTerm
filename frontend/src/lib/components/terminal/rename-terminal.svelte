<script lang="ts">
	import { Kind, SessionService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import type { Info } from '#lib/domain/types.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** A terminal of this computer. */
	let { terminal, onclose }: { terminal: Info; onclose: () => void } = $props();

	// The dialog is only open for one terminal, so later changes to it are ignored.
	// svelte-ignore state_referenced_locally
	const before = terminal.name;
	let name = $state(before);
	let error = $state('');
	let busy = $state(false);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await SessionService.RenameTerminal(terminal.id, name);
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
				<Dialog.Title>{t('Rename terminal {name}', { name: before })}</Dialog.Title>
				<Dialog.Description class="wrap-anywhere">
					{terminal.kind === Kind.Shell ? t('The shell keeps running.') : t('Agents also use this name over MCP. The session keeps running.')}
				</Dialog.Description>
			</Dialog.Header>
			<Field.Group>
				<Field.Field>
					<Field.Label for="terminal-name">{t('Name')}</Field.Label>
					<Input
						id="terminal-name"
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
