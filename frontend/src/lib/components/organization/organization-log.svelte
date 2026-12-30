<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { LogEntry, OrganizationDetails } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { eventText, mayManage } from '#lib/domain/organizations.ts';
	import { projectRoleName } from '#lib/domain/sharing.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { formatDateTime, t, tm } from '#lib/domain/i18n/index.ts';

	let { account, details }: { account: string; details: OrganizationDetails } = $props();

	let open = $state(false);
	let list = $state.raw<LogEntry[]>();
	let more = $state(false);
	let error = $state('');
	let saved = $state('');
	let busy = $state(false);

	/** The server only knows the ID of a project. This computer knows the names of its own. */
	const projectName = (id: string) => projects.local.find((p) => p.id === id)?.name;
	const when = (at: string) => formatDateTime(at, { dateStyle: 'medium', timeStyle: 'medium' });
	const about = (e: LogEntry) =>
		[
			e.subject,
			e.role && projectRoleName(e.role),
			e.host && (e.owner ? t('on {host} of {owner}', { host: e.host, owner: e.owner }) : t('on {host}', { host: e.host })),
			e.project && t('project {name}', { name: projectName(e.project) ?? e.project }),
			e.device && t('with {device}', { device: e.device }),
			e.result !== 'ok' && tm(e.result ?? '')
		]
			.filter(Boolean)
			.join(' · ');

	async function attempt(action: () => Promise<unknown>) {
		busy = true;
		error = saved = '';
		try {
			await action();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	const load = (before = 0) =>
		attempt(async () => {
			const next = (await OrganizationsService.Log(account, details.id, before)) ?? [];
			list = before ? [...(list ?? []), ...next] : next;
			more = next.length > 0;
		});

	function show() {
		open = true;
		list = undefined;
		void load();
	}

	const save = () => attempt(async () => (saved = (await OrganizationsService.ExportLog(account, details.id, details.name)) ? t('The log is saved.') : ''));
</script>

<section class="grid gap-2" aria-label={t('Log')}>
	<h4 class="font-medium">{t('Log')}</h4>
	<p class="text-muted-foreground">{t('Who has joined and left, what was changed, and who has connected to a computer.')}</p>
	<Button variant="outline" size="sm" class="justify-self-start" onclick={show}>{t('Open the log…')}</Button>
</section>

<Dialog.Root bind:open>
	<Dialog.Content class="flex max-h-[85vh] flex-col sm:max-w-2xl">
		<Dialog.Header>
			<Dialog.Title class="pr-8 wrap-anywhere">{t('Log of {name}', { name: details.name })}</Dialog.Title>
			<Dialog.Description>
				{mayManage(details.role) ? t('What members have done.') : t('What you have done, and what others did on your computers.')}
				{t('It never has what was typed or what was on a screen.')}
			</Dialog.Description>
		</Dialog.Header>
		<!-- It can be scrolled with the keyboard. -->
		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="min-h-0 flex-1 overflow-y-auto" tabindex="0" role="region" aria-label={t('Entries of the log')}>
			<ol class="grid gap-2 text-sm">
				{#each list ?? [] as e (e.id)}
					<li class="border-b pb-2">
						<p class="wrap-anywhere"><span class="font-medium" title={e.email}>{e.person || t('The server')}</span> {eventText(e)}</p>
						<p class="text-muted-foreground text-xs wrap-anywhere"><time datetime={e.time}>{when(e.time)}</time>{about(e) ? ` · ${about(e)}` : ''}</p>
					</li>
				{:else}
					{#if !error}<li class="text-muted-foreground">{list ? t('Nothing has happened yet.') : t('Loading…')}</li>{/if}
				{/each}
			</ol>
			{#if more}<Button variant="outline" size="sm" class="mt-2" disabled={busy} onclick={() => load(list?.at(-1)?.id)}>{t('Show older ones')}</Button>{/if}
		</div>
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<p class="text-sm" role="status">{saved}</p>
		<Dialog.Footer>
			<Button variant="outline" onclick={() => (open = false)}>{t('Close')}</Button>
			<Button disabled={busy || !list?.length} onclick={save}>{t('Export as JSON Lines…')}</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
