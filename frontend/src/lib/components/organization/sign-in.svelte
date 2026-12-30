<script lang="ts">
	import { onDestroy } from 'svelte';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { hostOf } from '#lib/domain/organizations.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		/** The server to sign in to again. Without it, the user enters one. */
		address?: string;
		onclose: () => void;
	}

	let { address: given, onclose }: Props = $props();

	// svelte-ignore state_referenced_locally
	let address = $state(hostOf(given ?? ''));
	let error = $state('');
	let call = $state.raw<ReturnType<typeof OrganizationsService.SignIn>>();

	onDestroy(() => void call?.cancel());

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = '';
		const mine = OrganizationsService.SignIn(given ?? address);
		call = mine;
		try {
			await mine;
			if (call === mine) onclose();
		} catch (e) {
			if (call === mine) error = errorText(e);
		} finally {
			if (call === mine) call = undefined;
		}
	}

	function cancel() {
		if (!call) return onclose();
		void call.cancel();
		call = undefined;
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md" onInteractOutside={(e) => call && e.preventDefault()}>
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('Sign in to a server')}</Dialog.Title>
				<Dialog.Description>{t('FoxTerm opens your browser. You never enter a password in FoxTerm.')}</Dialog.Description>
			</Dialog.Header>
			{#if call}
				<div class="grid gap-1 rounded-lg border px-4 py-3 text-sm" role="status">
					<p class="wrap-anywhere">{t('Sign in to {server} in your browser.', { server: hostOf(address) })}</p>
					<p class="text-muted-foreground">{t('Only continue there if the page shows the name of this computer.')}</p>
				</div>
			{:else}
				<Field.Field>
					<Field.Label for="server-address">{t('Server')}</Field.Label>
					<Input id="server-address" bind:value={address} readonly={!!given} required spellcheck="false" autocomplete="off" placeholder="foxterm.example.com" />
					{#if error}<Field.Error class="wrap-anywhere">{error}</Field.Error>{/if}
				</Field.Field>
			{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={cancel}>{t('Cancel')}</Button>
				{#if !call}<Button type="submit">{t('Open the browser')}</Button>{/if}
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
