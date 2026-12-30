<script lang="ts">
	import { Browser } from '#lib/infra/desktop.ts';
	import { onUpdateProgress, onUpdateReady } from '#lib/infra/events.ts';
	import { RemoteAccessService, UpdateService, Status } from '#lib/infra/backend.ts';
	import type { Update } from '#lib/domain/types.ts';
	import * as AlertDialog from '#lib/components/ui/alert-dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { t, tn } from '#lib/domain/i18n/index.ts';

	let { update, onclose }: { update: Update; onclose: () => void } = $props();

	let error = $state('');
	let install = $state.raw<ReturnType<typeof UpdateService.Install>>();
	let percent = $state(0);
	let restarting = $state(false);

	const running = $derived(
		projects.local.flatMap((p) => p.terminals ?? []).filter((t) => t.status !== Status.Saved && t.status !== Status.Ended).length
	);

	let connected = $state(0);
	void RemoteAccessService.State().then((s) => (connected = new Set(s.connections?.map((c) => c.deviceId)).size), () => {});

	$effect(() => {
		const offs = [
			onUpdateProgress((e) => {
				if (e.data.total) percent = Math.floor((e.data.written / e.data.total) * 100);
			}),
			// From here on the update can no longer be cancelled.
			onUpdateReady(() => (restarting = true))
		];
		return () => offs.forEach((off) => off());
	});

	async function run() {
		error = '';
		percent = 0;
		const call = UpdateService.Install();
		install = call;
		try {
			await call;
		} catch (e) {
			// After a cancel the dialog is already closed.
			error = errorText(e);
			install = undefined;
			restarting = false;
		}
	}

	function close() {
		if (restarting) return;
		void install?.cancel();
		onclose();
	}
</script>

<AlertDialog.Root open onOpenChange={(open) => !open && close()}>
	<AlertDialog.Content>
		<AlertDialog.Header>
			<AlertDialog.Title>{t('Update to v{version}?', { version: update.version })}</AlertDialog.Title>
			<AlertDialog.Description>
				{t('The app will restart.')}
				{#if running}
					{tn(running, '{count} running terminal will be stopped.', '{count} running terminals will be stopped.')}
				{/if}
				{#if connected}
					{tn(
						connected,
						'One of your other computers is connected to this one and will be disconnected.',
						'{count} of your other computers are connected to this one and will be disconnected.'
					)}
				{/if}
				{t('Your projects and terminals are saved: Claude Code and Codex continue their last conversation when you open them again, and shells start fresh.')}
			</AlertDialog.Description>
		</AlertDialog.Header>
		<button class="text-muted-foreground hover:text-foreground w-fit text-sm underline underline-offset-4" onclick={() => Browser.OpenURL(update.notesUrl)}>
			{t("What's new")}
		</button>
		{#if install}
			<div class="grid gap-1.5">
				<p class="text-muted-foreground text-sm" aria-live="polite">{restarting ? t('Restarting…') : t('Downloading…')}</p>
				<div class="bg-muted h-1.5 overflow-hidden rounded-full" role="progressbar" aria-label={t('Download')} aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}>
					<div class="bg-primary h-full transition-[width]" style:width="{percent}%"></div>
				</div>
			</div>
		{/if}
		{#if error}<p class="text-destructive text-sm break-words" role="alert">{error}</p>{/if}
		<AlertDialog.Footer>
			<AlertDialog.Cancel disabled={restarting}>{t('Cancel')}</AlertDialog.Cancel>
			<AlertDialog.Action disabled={!!install} onclick={run}>{t('Update and restart')}</AlertDialog.Action>
		</AlertDialog.Footer>
	</AlertDialog.Content>
</AlertDialog.Root>
