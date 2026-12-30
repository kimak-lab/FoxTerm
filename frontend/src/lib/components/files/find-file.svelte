<script lang="ts">
	import { onMount } from 'svelte';
	import { SessionService } from '#lib/infra/backend.ts';
	import FileName from '#lib/components/files/file-name.svelte';
	import * as Command from '#lib/components/ui/command/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { findFiles, prepare, type Candidate } from '#lib/domain/find.ts';
	import { visibleName } from '#lib/domain/names.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { formatNumber, t } from '#lib/domain/i18n/index.ts';

	interface Props {
		projectId: string;
		projectName: string;
		/** The user has chosen a file. The search closes. */
		onopen: (path: string) => void;
		onclose: () => void;
		/** Where the keyboard goes after a file was chosen. Without one, it goes back to where it was. */
		focusAfter: () => HTMLElement | null | undefined;
	}

	let { projectId, projectName, onopen, onclose, focusAfter }: Props = $props();

	/** More than this many matches are not listed: typing more narrows them down. */
	const SHOWN = 50;

	let open = $state(true);
	let chosen = false;
	let candidates = $state.raw<Candidate[]>();
	/** The project has files that are not searched. */
	let truncated = $state(false);
	let error = $state('');
	let query = $state('');
	/** The item where the keyboard is. */
	let value = $state('');

	const found = $derived(candidates && findFiles(candidates, query, SHOWN));

	// Items are told apart by their value, from which spaces at the ends are cut off.
	const valueOf = (path: string) => JSON.stringify(path);

	// Enter opens the best match, also after the matches changed.
	$effect(() => {
		value = found?.paths.length ? valueOf(found.paths[0]) : '';
	});

	// The files are listed anew each time, and Go stops listing them if the search is closed first.
	onMount(() => {
		let gone = false;
		const call = SessionService.FindFiles(projectId);
		call.then(
			(result) => {
				if (gone) return;
				candidates = prepare(result.files ?? []);
				truncated = result.truncated;
			},
			(e) => {
				if (!gone) error = errorText(e);
			}
		);
		return () => {
			gone = true;
			void call.cancel();
		};
	});

	function choose(path: string) {
		chosen = true;
		onopen(path);
		open = false;
	}
</script>

<Dialog.Root bind:open onOpenChangeComplete={(open) => !open && onclose()}>
	<Dialog.Content
		class="top-[10%] translate-y-0 gap-0 overflow-hidden p-0 sm:max-w-xl"
		showCloseButton={false}
		onCloseAutoFocus={(e) => {
			const target = chosen && focusAfter();
			if (!target) return;
			e.preventDefault();
			target.focus();
		}}
	>
		<Dialog.Header class="sr-only">
			<Dialog.Title>{t('Go to file')}</Dialog.Title>
			<Dialog.Description>{t('Find a file of {project} by its name or path.', { project: projectName })}</Dialog.Description>
		</Dialog.Header>
		<!-- The matches are ranked here, not by the component. -->
		<Command.Root shouldFilter={false} bind:value label={t('Files of {project}', { project: projectName })}>
			<Command.Input bind:value={query} placeholder={t('Type a part of a name or path')} aria-label={t('Name of the file')} />
			<Command.List class="mt-1 max-h-[min(24rem,60vh)]">
				{#if error}
					<p class="text-destructive p-3 text-xs wrap-anywhere" role="alert">{error}</p>
				{:else if !found}
					<p class="text-muted-foreground p-3 text-xs italic" role="status">{t('Looking for the files of the project…')}</p>
				{:else if !found.paths.length}
					<p class="text-muted-foreground p-3 text-xs" role="status">{candidates?.length ? t('No file matches.') : t('No files found.')}</p>
				{/if}
				{#each found?.paths ?? [] as path (path)}
					{const slash = path.lastIndexOf('/')}
					<Command.Item value={valueOf(path)} title={visibleName(path)} onSelect={() => choose(path)}>
						<span class="max-w-[70%] shrink-0 truncate"><FileName name={path.slice(slash + 1)} /></span>
						{#if slash > 0}
							<span class="text-muted-foreground min-w-0 truncate text-xs"><FileName name={path.slice(0, slash)} /></span>
						{/if}
					</Command.Item>
				{/each}
			</Command.List>
			{#if truncated || (found && found.total > found.paths.length)}
				<div class="text-muted-foreground border-t px-2 py-1 text-xs" role="status">
					{#if found && found.total > found.paths.length}
						<p>{t('The first {shown} of {total} files. Type more to narrow them down.', { shown: found.paths.length, total: formatNumber(found.total) })}</p>
					{/if}
					{#if truncated}
						<p class="text-amber-700 dark:text-amber-300">{t('This project is too large to search in full, so some of its files are not found here.')}</p>
					{/if}
				</div>
			{/if}
		</Command.Root>
	</Dialog.Content>
</Dialog.Root>
