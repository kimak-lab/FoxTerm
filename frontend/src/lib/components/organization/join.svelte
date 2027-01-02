<script lang="ts">
	import { onDestroy } from 'svelte';
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { InvitationState } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { hostOf, labelOf } from '#lib/domain/organizations.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { onclose, onjoined }: { onclose: () => void; onjoined: () => void } = $props();

	let link = $state('');
	let error = $state('');
	let busy = $state(false);
	let found = $state.raw<InvitationState>();
	let waiting = $state(false);
	let member = $state.raw<string[]>();
	let signingIn = $state.raw<ReturnType<typeof OrganizationsService.SignIn>>();

	onDestroy(() => void signingIn?.cancel());

	async function look() {
		found = (await OrganizationsService.LookAtInvitation(link)) ?? undefined;
	}

	async function step() {
		if (!found) return look();
		if (!found.invited) {
			signingIn = OrganizationsService.SignIn(found.address);
			let account: string;
			try {
				account = await signingIn;
			} finally {
				signingIn = undefined;
			}
			try {
				await look();
			} catch (e) {
				// Signing in with the invited address joins already, and the link is used up then.
				const view = await OrganizationsService.Look(account);
				const names = view?.me.organizations?.map((o) => o.name) ?? [];
				if (!names.length) throw e;
				member = names;
				onjoined();
			}
			return;
		}
		const got = await OrganizationsService.Accept(found.invited.account, link);
		onjoined();
		if (got.waiting) waiting = true;
		else onclose();
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		busy = true;
		error = '';
		try {
			await step();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-md" onInteractOutside={(e) => busy && e.preventDefault()}>
		<form onsubmit={submit} class="grid gap-4">
			<Dialog.Header>
				<Dialog.Title>{t('Join with an invitation')}</Dialog.Title>
				<Dialog.Description>
					{found ? t('Joining shares nothing of this computer.') : t('Paste the whole link that you were sent.')}
				</Dialog.Description>
			</Dialog.Header>
			{#if member}
				<p class="rounded-lg border px-4 py-3 text-sm wrap-anywhere" role="status">{t('You are signed in, and in {organizations}.', { organizations: member.join(', ') })}</p>
			{:else if waiting}
				<p class="rounded-lg border px-4 py-3 text-sm" role="status">
					{t('The login provider has not confirmed your email address, so an Owner or Admin has to let you in. Tell them that you are waiting.')}
				</p>
			{:else if signingIn}
				<div class="grid gap-1 rounded-lg border px-4 py-3 text-sm" role="status">
					<p class="wrap-anywhere">{t('Sign in to {server} in your browser.', { server: hostOf(found?.address ?? '') })}</p>
					<p class="text-muted-foreground">{t('Only continue there if the page shows the name of this computer.')}</p>
				</div>
			{:else if found?.invited}
				<div class="grid gap-1 rounded-lg border px-4 py-3 text-sm">
					<p class="font-medium wrap-anywhere">{found.invited.info.organization}</p>
					<p class="text-muted-foreground wrap-anywhere">{t('You join as {role} on {server}.', { role: labelOf(found.invited.info.role), server: hostOf(found.address) })}</p>
					<p class="text-muted-foreground">{t('Its wiki can be read and changed by everybody in it, and read by whoever runs the server.')}</p>
					<p class="text-muted-foreground">{t('Your chats with bots only get to the server if you want that. FoxTerm asks you first.')}</p>
				</div>
			{:else if found}
				<p class="rounded-lg border px-4 py-3 text-sm wrap-anywhere">
					{t('This invitation is on {server}. Sign in there first, and only if you know this server.', { server: hostOf(found.address) })}
				</p>
			{:else}
				<Field.Field>
					<Field.Label for="invitation-link">{t('Invitation')}</Field.Label>
					<Input id="invitation-link" bind:value={link} required spellcheck="false" autocomplete="off" placeholder="https://foxterm.example.com/invite#…" />
				</Field.Field>
			{/if}
			{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
			<Dialog.Footer>
				<Button variant="outline" onclick={onclose}>{waiting || member ? t('Close') : t('Cancel')}</Button>
				{#if !waiting && !member && !signingIn}
					<Button type="submit" disabled={busy}>{!found ? t('Continue') : found.invited ? t('Join') : t('Open the browser')}</Button>
				{/if}
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
