<!--
	The only place where language support is turned on. A language server can run code of the project, so
	the user sees what would run, and from where, before allowing it.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { LanguageService } from '#lib/infra/backend.ts';
	import type { Server, LanguageServers as Status, Project } from '#lib/domain/types.ts';
	import FileName from '#lib/components/files/file-name.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import type { LanguageStatus } from '#lib/state/language.svelte.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	let { project, language, onclose }: { project: Project; language: LanguageStatus; onclose: () => void } = $props();

	/** What the user is asked about. It does not change under them: Go refuses if it is not so any more. */
	let asked = $state.raw<Status>();
	let error = $state('');
	let busy = $state(false);

	const servers = $derived(asked?.servers ?? []);
	const programs = $derived(servers.filter((s) => s.program.path).map((s) => s.program));
	const anyAllowed = $derived(servers.some((s) => s.allowed));
	const canAllow = $derived(servers.some((s) => s.program.path && !s.allowed));

	async function look() {
		await language.refresh();
		asked = language.status;
	}
	onMount(() => void look());

	/** How the server is doing now. */
	function stateOf({ language: id }: Server): string {
		const server = language.status?.servers?.find((s) => s.language === id);
		if (!server?.allowed) return '';
		if (server.state === 'failed') return t('On, but it stopped: {error}', { error: tm(server.error) });
		if (server.state === 'running') return t('On, and running.');
		return server.state === 'starting' ? t('On, and starting.') : t('On. It starts when it is needed.');
	}

	async function change(action: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await action();
			void language.refresh();
			onclose();
		} catch (e) {
			error = errorText(e);
			// What has changed is shown, to be looked at before it is allowed.
			await look();
		} finally {
			busy = false;
		}
	}
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="flex max-h-[calc(100svh-2rem)] flex-col sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title class="wrap-anywhere">{t('Language support for {project}', { project: project.name })}</Dialog.Title>
			<Dialog.Description>
				{t('Go to definition, information about what is under the pointer, and errors in the files panel. A language server can run code from the project. Only turn this on if you trust it.')}
			</Dialog.Description>
		</Dialog.Header>
		<div class="grid min-h-0 gap-3 overflow-y-auto">
			{#if !asked}
				{#if !language.error}<p class="text-muted-foreground italic" role="status">{t('Looking for language servers…')}</p>{/if}
			{:else}
				{#if asked.warning}<p class="rounded-md bg-amber-500/10 px-2 py-1 wrap-anywhere">{tm(asked.warning)}</p>{/if}
				<p class="wrap-anywhere">
					{const folder = $derived(t('Folder: {folder}').split('{folder}'))}
					{folder[0]}<FileName name={asked.folder} class="font-mono text-xs whitespace-pre-wrap" />{folder[1]}
				</p>
				<ul class="grid gap-3">
					{#each servers as server (server.language)}
						<li class="grid gap-1 rounded-md border p-2">
							<p class="font-medium">
								{server.name}
								<span class="text-muted-foreground font-normal">({server.extensions?.join(', ')})</span>
							</p>
							{#if server.program.path}
								<p class="wrap-anywhere">
									{const run = $derived(t('FoxTerm will run {program} in this project.').split('{program}'))}
									{run[0]}<FileName name={server.program.path} class="font-mono text-xs whitespace-pre-wrap" />{run[1]}
								</p>
								{#if server.program.goPath}
									<p class="wrap-anywhere">
										{const runs = $derived(t('It runs {program}, and with it the Go tools and the C compiler on the code of the project.').split('{program}'))}
										{runs[0]}<FileName name={server.program.goPath} class="font-mono text-xs whitespace-pre-wrap" />{runs[1]}
									</p>
								{/if}
							{:else}
								<p class="text-muted-foreground wrap-anywhere">{tm(server.problem)}</p>
							{/if}
							{#if stateOf(server)}<p class="text-muted-foreground text-xs wrap-anywhere">{stateOf(server)}</p>{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</div>
		{#if error || language.error}<p class="text-destructive wrap-anywhere" role="alert">{error || language.error}</p>{/if}
		<Dialog.Footer>
			<Button variant="outline" onclick={onclose}>{canAllow ? t('Cancel') : t('Close')}</Button>
			{#if anyAllowed}
				<Button variant="destructive" disabled={busy} onclick={() => change(() => LanguageService.TurnOff(language.projectId))}>{t('Turn off')}</Button>
			{/if}
			{#if canAllow}
				<Button disabled={busy} onclick={() => change(() => LanguageService.Allow(language.projectId, asked!.folder, programs))}>{t('Turn on')}</Button>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
