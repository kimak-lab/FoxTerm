<script lang="ts">
	import { Browser } from '#lib/infra/desktop.ts';
	import { on } from '#lib/infra/events.ts';
	import { onDestroy } from 'svelte';
	import { RemoteComputersService } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	interface Props {
		onclose: () => void;
		onadded: (id: string) => void;
	}

	let { onclose, onadded }: Props = $props();

	const GUIDE = 'https://github.com/kimak-lab/FoxTerm/blob/main/docs/remote-access.md';

	let address = $state('');
	let name = $state('');
	let error = $state('');
	let code = $state('');
	let call = $state.raw<ReturnType<typeof RemoteComputersService.Add>>();

	/** The computer in an address, which can have a port. */
	const suggested = $derived(address.trim().replace(/^.*@/, '').replace(/^\[(.*)\](:\d+)?$|^([^:]*):\d+$/, '$1$3'));

	$effect(() => on('pairing-code', (e) => (code = call ? e.data : '')));
	onDestroy(() => void call?.cancel());

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		error = code = '';
		const mine = RemoteComputersService.Add(name.trim() || suggested, address);
		call = mine;
		try {
			const result = await mine;
			if (call !== mine) return;
			if (result.id) {
				onadded(result.id);
				onclose();
				return;
			}
			error = result.message;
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
		code = '';
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content
		class="sm:max-w-md"
		onOpenAutoFocus={(e) => {
			// Not the link, which comes first.
			e.preventDefault();
			document.getElementById('address')?.focus();
		}}
		onInteractOutside={(e) => call && e.preventDefault()}
	>
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('Add computer')}</Dialog.Title>
				<Dialog.Description>
					{t('Use the terminals of another computer of yours. On that computer, open Settings > Remote access in FoxTerm, turn it on, and choose Add a device.')}
					<button type="button" class="hover:text-primary underline underline-offset-4" onclick={() => Browser.OpenURL(GUIDE)}>{t('How to set it up')}</button>
				</Dialog.Description>
			</Dialog.Header>
			{#if call}
				<div class="grid gap-1 rounded-lg border px-4 py-3 text-sm" role="status">
					{#if code}
						<p>{t('Approve this computer on {name}, but only if it shows the same code:', { name: name.trim() || suggested })}</p>
						<p class="font-mono text-2xl tracking-widest select-text">{code}</p>
					{:else}
						<p>{t('Connecting to {address}…', { address })}</p>
					{/if}
				</div>
			{:else}
				<Field.Group>
					<Field.Field>
						<Field.Label for="address">{t('Address')}</Field.Label>
						<Input id="address" bind:value={address} required spellcheck="false" autocomplete="off" placeholder={t('computer or 192.168.1.20')} />
						<Field.Description>{t('Its name or IP address in your local network or a VPN. Add a port only if you have changed it there, such as computer:30000.')}</Field.Description>
					</Field.Field>
					<Field.Field>
						<Field.Label for="computer-name">{t('Name (optional)')}</Field.Label>
						<Input id="computer-name" bind:value={name} maxlength={64} spellcheck="false" autocomplete="off" placeholder={suggested || t('From the address')} />
					</Field.Field>
					{#if error}<Field.Error class="whitespace-pre-line wrap-anywhere">{tm(error)}</Field.Error>{/if}
				</Field.Group>
			{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={cancel}>{t('Cancel')}</Button>
				{#if !call}<Button type="submit">{t('Connect')}</Button>{/if}
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
