<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import { Clipboard } from '#lib/infra/desktop.ts';
	import type { Directory, OrganizationDetails } from '#lib/domain/types.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Input } from '#lib/components/ui/input/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { directoryText } from '#lib/domain/organizations.ts';
	import type { Question } from '#lib/domain/question.ts';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	interface Props {
		account: string;
		/** Only an Owner may ask for it. */
		details: OrganizationDetails;
		onchange: () => Promise<unknown>;
	}

	let { account, details, onchange }: Props = $props();

	const uid = $props.id();
	let directory = $state.raw<Directory>();
	/** What the server has just made, which it does not keep. */
	let token = $state('');
	let said = $state('');
	let error = $state('');
	let question = $state.raw<Question>();

	const load = async () => (directory = (await OrganizationsService.Directory(account, details.id)) ?? undefined);

	$effect(() => {
		void details; // something may have changed
		load().catch((e) => (error = errorText(e)));
	});

	async function connect(again: boolean) {
		said = error = '';
		const next = await OrganizationsService.ConnectDirectory(account, details.id, again);
		token = next?.token ?? '';
		await load();
	}

	const askOn = () =>
		(question = {
			title: t('Connect the directory of your company to {name}?', { name: details.name }),
			description:
				t('Whoever it has can join as Member by signing in, without an invitation, and loses access when it turns them off. It can also make groups. So whoever manages the directory, or has its token, decides who sees what is shared with those groups. It cannot make or remove an Owner.'),
			action: t('Connect'),
			run: () => connect(false)
		});

	const askToken = () =>
		(question = {
			title: t('Make a new token?'),
			description: t('The old one stops working at once. The directory changes nothing here until it has the new one.'),
			action: t('Make a new token'),
			run: () => connect(true)
		});

	const askOff = () =>
		(question = {
			title: t('Disconnect the directory from {name}?', { name: details.name }),
			description: t('Members and groups stay, and you manage them here again. Whoever leaves the company then keeps access until you remove them.'),
			action: t('Disconnect'),
			run: async () => {
				await OrganizationsService.DisconnectDirectory(account, details.id);
				token = '';
				await load();
				await onchange();
			}
		});

	async function copy(done: string, text: string) {
		try {
			await Clipboard.SetText(text);
			said = done;
		} catch (e) {
			said = errorText(e);
		}
	}
</script>

{#if directory || error}
	<section class="grid gap-2" aria-label={t('Directory of {name}', { name: details.name })}>
		<div class="flex flex-wrap items-center gap-2">
			<h4 class="flex-1 font-medium">{t('Company directory')}</h4>
			{#if directory?.on}
				<Button variant="outline" size="sm" onclick={askToken}>{t('New token…')}</Button>
				<Button variant="outline" size="sm" onclick={askOff}>{t('Disconnect…')}</Button>
			{:else if directory}
				<Button variant="outline" size="sm" onclick={askOn}>{t('Connect…')}</Button>
			{/if}
		</div>
		{#if directory?.on}
			<p class="text-muted-foreground text-sm wrap-anywhere">{directoryText(directory, formatDateTime)}</p>
			{#if directory.noToken}
				<p class="text-sm" role="status">{t('The server was restored from a backup, so the old token does not work anymore. Make a new one, and enter it in the directory.')}</p>
			{:else if !directory.maker}
				<p class="text-sm" role="status">{t('Who made the token is no Owner anymore, and may still know it. Make a new one.')}</p>
			{/if}
			{#if token}
				<div class="grid gap-3 rounded-lg border px-3 py-3">
					<p class="text-sm">{t('Enter both in the settings of the directory, for SCIM 2.0. The token is not shown again.')}</p>
					<Field.Field>
						<Field.Label for="{uid}-url">{t('Address')}</Field.Label>
						<div class="flex items-center gap-2">
							<Input id="{uid}-url" readonly value={directory.url} class="font-mono text-xs" onfocus={(e) => e.currentTarget.select()} />
							<Button variant="outline" aria-label={t('Copy the address')} onclick={() => copy(t('Address copied.'), directory?.url ?? '')}>{t('Copy')}</Button>
						</div>
					</Field.Field>
					<Field.Field>
						<Field.Label for="{uid}-token">{t('Token')}</Field.Label>
						<div class="flex items-center gap-2">
							<Input id="{uid}-token" readonly value={token} class="font-mono text-xs" onfocus={(e) => e.currentTarget.select()} />
							<Button variant="outline" aria-label={t('Copy the token')} onclick={() => copy(t('Token copied.'), token)}>{t('Copy')}</Button>
						</div>
					</Field.Field>
					<p class="text-muted-foreground text-sm" aria-live="polite">{said}</p>
				</div>
			{/if}
			{#if directory.apart?.length}
				<div class="grid gap-1 rounded-lg border border-amber-500/70 px-3 py-2 text-sm">
					<p>{t('The directory does not manage these members, because the login provider has not confirmed lately that the address is theirs. Remove them yourself when they leave:')}</p>
					<ul class="list-disc pl-5">
						{#each directory.apart as a (a.member)}
							<li class="wrap-anywhere">
								{a.inactive
									? t('{name} ({email}): turned off in the directory, so they have probably left', { name: a.name, email: a.email })
									: `${a.name} (${a.email})`}
							</li>
						{/each}
					</ul>
				</div>
			{/if}
		{:else if directory}
			<p class="text-muted-foreground text-sm">{t('With Okta, Microsoft Entra ID, or another directory with SCIM 2.0, whoever leaves the company loses access here too.')}</p>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	</section>
{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
