<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { GuestRequest } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { shortName } from '#lib/domain/sharing.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import MatchCode from './match-code.svelte';
	import { t } from '#lib/domain/i18n/index.ts';

	let { request, onclose }: { request: GuestRequest; onclose: () => void } = $props();

	let error = $state('');
	let busy = $state(false);
	const name = $derived(shortName(request.name));
	const org = $derived(organizations.memberships.find((m) => m.account === request.account && m.org === request.org)?.name);

	async function answer(run: (id: string) => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await run(request.id);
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
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{request.relayed ? t('Let {name} in over the internet?', { name }) : t('Let {name} in?', { name })}</Dialog.Title>
			<Dialog.Description class="wrap-anywhere">
				{org
					? t('{name}, from {organization}, asks from a computer that you have not let in before.', { name: request.name, organization: org })
					: t('{name} asks from a computer that you have not let in before.', { name: request.name })}
				{request.computer ? t('It calls itself {computer}.', { computer: request.computer }) : ''}
			</Dialog.Description>
		</Dialog.Header>
		<div class="grid gap-1 rounded-lg border px-4 py-3 text-sm">
			<p>{t('Call {name}, or ask them in another way that you trust. Let them in only if their FoxTerm shows the same code:', { name })}</p>
			<MatchCode code={request.code} class="text-2xl" />
		</div>
		<p class="text-muted-foreground text-sm">
			{request.relayed
				? t('Then this computer can use what you share with {name}, now and later, also over the internet.', { name })
				: t('Then this computer can use what you share with {name}, now and later.', { name })}
		</p>
		{#if request.full}
			<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
				{t('{name} has full access to a project of yours: whoever uses this computer can type in its terminals, and run anything here.', { name })}
			</p>
		{/if}
		{#if request.screen}
			<p class="rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
				{request.control
					? t('You share your screen with {name}: whoever uses this computer sees everything on it, and can use the mouse and keyboard as you.', { name })
					: t('You share your screen with {name}: whoever uses this computer sees everything on it.', { name })}
			</p>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<Dialog.Footer>
			<Button variant="outline" disabled={busy} onclick={() => answer(OrganizationsService.RefuseGuest)}>{t('Refuse')}</Button>
			<Button disabled={busy} onclick={() => answer(OrganizationsService.ApproveGuest)}>{t('The codes are the same, let them in')}</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
