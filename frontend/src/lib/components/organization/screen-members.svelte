<script lang="ts">
	import { OrganizationsService } from '#lib/infra/backend.ts';
	import type { ScreenShare } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { screenShareState } from '#lib/domain/sharing.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import ShareScreen from './share-screen.svelte';
	import { formatDateTime, t } from '#lib/domain/i18n/index.ts';

	/** Members of organizations who may see the screen of this computer. */
	let { setUp }: { setUp: boolean } = $props();

	let shares = $state.raw<ScreenShare[]>([]);
	let choosing = $state(false);
	let busy = $state(false);
	let error = $state('');

	const orgOf = (s: ScreenShare) => organizations.memberships.find((m) => m.account === s.account && m.org === s.org)?.name;

	async function load() {
		try {
			shares = (await OrganizationsService.ScreenShares()) ?? [];
		} catch (e) {
			error = errorText(e);
		}
	}

	$effect(() => {
		// Something has changed, or ended.
		void organizations.shared;
		void load();
	});

	async function stop(s: ScreenShare) {
		busy = true;
		error = '';
		try {
			await OrganizationsService.UnshareScreen(s.account, s.org, s.member);
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
		await load();
	}
</script>

{#if organizations.memberships.length || shares.length}
	<div class="grid gap-3">
		<div class="flex flex-wrap items-center gap-3">
			<div class="min-w-0 flex-1 basis-64 text-sm">
				<p>{t('Members of your organizations')}</p>
				<p class="text-muted-foreground">
					{t('Show a person the screen or a window until you stop, or let them use the mouse and keyboard. Sharing a project does not share the screen.')}
				</p>
			</div>
			{#if organizations.memberships.length}
				<Button variant="outline" size="sm" onclick={() => (choosing = true)}>{t('Share with a member…')}</Button>
			{/if}
		</div>
		{#if shares.length}
			<ul class="grid gap-2" aria-label={t('The screen is shared with')}>
				{#each shares as s (`${s.account} ${s.org} ${s.member}`)}
					<li class="flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2 text-sm">
						<div class="min-w-0 flex-1 basis-48">
							<p class="font-medium wrap-anywhere">{s.email ? `${s.name} (${s.email})` : s.name}</p>
							<p class="text-muted-foreground wrap-anywhere">{orgOf(s) ? `${orgOf(s)} · ` : ''}{screenShareState(s, formatDateTime(s.until))}</p>
						</div>
						<Button variant="outline" size="sm" disabled={busy} aria-label={s.over ? t('Remove {name}', { name: s.name }) : t('Stop sharing the screen with {name}', { name: s.name })} onclick={() => stop(s)}>
							{s.over ? t('Remove') : t('Stop')}
						</Button>
					</li>
				{/each}
			</ul>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
	</div>
{/if}

{#if choosing}<ShareScreen {setUp} onclose={() => ((choosing = false), void load())} />{/if}
