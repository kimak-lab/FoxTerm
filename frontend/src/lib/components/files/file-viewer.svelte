<script lang="ts">
	import CircleCheckIcon from '@lucide/svelte/icons/circle-check';
	import CircleXIcon from '@lucide/svelte/icons/circle-x';
	import DefinitionIcon from '@lucide/svelte/icons/corner-down-right';
	import InfoIcon from '@lucide/svelte/icons/info';
	import LoaderIcon from '@lucide/svelte/icons/loader-circle';
	import SearchIcon from '@lucide/svelte/icons/search';
	import WarningIcon from '@lucide/svelte/icons/triangle-alert';
	import XIcon from '@lucide/svelte/icons/x';
	import { on } from '#lib/infra/events.ts';
	import { onMount, tick, untrack } from 'svelte';
	import { LanguageService, SessionService } from '#lib/infra/backend.ts';
	import type { ProjectFile as FileData, Project, Server } from '#lib/domain/types.ts';
	import OpenInButton from '#lib/components/editors/open-in-button.svelte';
	import FileName from '#lib/components/files/file-name.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import type { Viewer } from '#lib/infra/editor.ts';
	import type { ProjectFiles } from '#lib/state/files.svelte.ts';
	import { FileLanguage } from '#lib/state/language.svelte.ts';
	import { counts } from '#lib/domain/lsp.ts';
	import { visibleName } from '#lib/domain/names.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { fontFamily } from '#lib/infra/themes.ts';
	import { cutShort, notesOf, shownOf, sizeText, stillRevealed } from '#lib/domain/viewer.ts';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	interface Props {
		project: Project;
		files: ProjectFiles;
		path: string;
		/** The language server for this kind of file, if there is support for it. */
		server?: Server;
		onclose: () => void;
	}

	/** One file, for as long as it is shown: give another file another viewer. */
	let { project, files, path, server, onclose }: Props = $props();

	/** How long to wait before reading again a file that seems to be only partly written. */
	const SETTLE = 400;

	let file = $state.raw<FileData>();
	let editor = $state.raw<typeof import('#lib/infra/editor.ts')>();
	/** Why there is nothing to show of the file. */
	let error = $state('');
	/** Why what is shown could not be read again. */
	let problem = $state('');
	/** The user has asked to see a file with a secret name. It is covered again with a new viewer. */
	let revealed = $state(false);
	/** It was covered again, because it is not the file that the user asked to see. */
	let coveredAgain = $state(false);
	let viewer = $state.raw<Viewer>();
	let section = $state<HTMLElement>();

	/** Where links led from the path when the user asked to see the file. */
	let seen = '';
	/** The file has not been there since it was last read. */
	let wasGone = false;
	/** What is shown may not be up to date. */
	let stale = false;
	let reading: Promise<void> | undefined;
	let destroyed = false;
	/** The latest call for the file. */
	let call: ReturnType<typeof SessionService.ReadFile> | undefined;

	const shown = $derived(file && shownOf(file, revealed));
	const name = $derived(visibleName(path.slice(path.lastIndexOf('/') + 1)));

	// svelte-ignore state_referenced_locally
	const language = new FileLanguage(files.projectId, path, (place) => files.openAt(place.path, place.line, place.column));
	/** A language server may be asked about what is shown. Never about a file with a secret name. */
	const supported = $derived(shown === 'text' && !file!.secret && !file!.truncated && !!server?.allowed);
	const text = $derived(file?.text);
	const total = $derived(counts(language.problems ?? []));
	const serverName = $derived(server?.name ?? '');
	/** Why the server has stopped, or did not answer. */
	const failure = $derived(supported ? language.failure || (server?.state === 'failed' ? tm(server.error) : '') : '');
	const waiting = $derived(supported && (language.slow || server?.state === 'starting'));

	// The errors are asked for when a file is shown, when it changes, and when the server asks for it.
	// Not on other news of the server, which would start it again after it was stopped for not being used.
	$effect(() => {
		void text;
		if (supported) untrack(() => void language.check());
		else untrack(() => language.reset());
	});
	$effect(() =>
		on('language-changed', (e) => {
			if (e.data.projectId === files.projectId && e.data.diagnostics && supported) void language.check();
		})
	);
	$effect(() => {
		if (language.problems) viewer?.problems(language.problems);
	});
	$effect(() => () => language.close());

	async function retry() {
		// The server is not started again right away after it has failed, unless it is stopped first.
		await LanguageService.Stop(files.projectId).catch(() => {});
		language.failure = '';
		void language.check();
	}

	function dismiss() {
		language.dismiss();
		viewer?.view.focus();
	}

	onMount(() => {
		const changed = (gone: boolean) => {
			wasGone ||= gone;
			void load();
		};
		files.onfile = changed;
		void load();
		return () => {
			destroyed = true;
			// A large file from another computer is not wanted anymore, and would hold up the next one.
			void call?.cancel();
			if (files.onfile === changed) files.onfile = undefined;
		};
	});

	/**
	 * Reads until what is shown is up to date. There is one read at a time, and every answer is used,
	 * so that a file that keeps changing is still shown.
	 */
	function load(): Promise<void> {
		stale = true;
		reading ??= (async () => {
			while (stale && !destroyed) {
				stale = false;
				await read();
			}
			reading = undefined;
		})();
		return reading;
	}

	function ask(reveal: boolean) {
		call = SessionService.ReadFile(files.projectId, path, reveal);
		return call;
	}

	/** Asks Go for the file, with the content of a secret one only if it is the one that was shown. */
	async function readFile(reveal: boolean, gone: boolean): Promise<FileData> {
		if (reveal) {
			// Looked at without the content first: the path may stand for another file by now.
			const facts = await ask(false);
			if (destroyed || !stillRevealed(seen, facts, gone)) return facts;
		}
		return ask(reveal);
	}

	async function read() {
		const reveal = revealed;
		const gone = wasGone;
		wasGone = false;
		try {
			// Watched first, so that no change after the read is missed.
			await files.watch();
			let [next, module] = await Promise.all([readFile(reveal, gone), import('#lib/infra/editor.ts')]);
			if (!destroyed && shown === 'text' && !next.binary && cutShort(file!.text, next.text)) {
				await new Promise((resolve) => setTimeout(resolve, SETTLE));
				next = await readFile(reveal, gone);
			}
			// If Show was pressed during the read, the one that follows takes its place.
			if (destroyed || reveal !== revealed) return;
			editor = module;
			take(next, gone);
		} catch (e) {
			// The last content stays, also if the viewer was closed in between.
			const kept = file ? undefined : files.lastRead;
			const module = kept && (await import('#lib/infra/editor.ts').catch(() => undefined));
			if (destroyed) return;
			wasGone = true;
			if (module) {
				editor = module;
				file = kept;
			}
			if (file) problem = errorText(e);
			else {
				error = errorText(e);
				// Not later, when it would take the keyboard from wherever it is by then.
				files.jump = undefined;
			}
		}
	}

	/** Shows what was read, if it is what the user asked for. */
	function take(next: FileData, gone: boolean) {
		const focused = section?.contains(document.activeElement);
		if (revealed && !stillRevealed(seen, next, gone)) {
			revealed = false;
			coveredAgain = true;
			// The user has not asked to see this file.
			if (next.secret) next = { ...next, text: '' };
		}
		error = problem = '';
		// Not if another file has been opened by now.
		if (files.file === path) files.lastRead = next.secret ? undefined : next;
		// The same content is reported at times, and there is nothing to do then.
		if (!file || (Object.keys(next) as (keyof FileData)[]).some((key) => next[key] !== file![key])) file = next;
		// The editor can be gone, and the keyboard with it.
		if (focused) {
			void tick().then(() => {
				if (document.activeElement === document.body) section?.focus();
			});
		}
	}

	/** Reads again, after the user pressed a button that is gone once that is done. */
	async function again() {
		error = '';
		await load();
		await tick();
		if (document.activeElement !== document.body) return;
		(viewer?.view.contentDOM ?? section)?.focus();
	}

	function reveal() {
		seen = file!.linkedTo;
		// What is there has no content, so it must not pass for an empty file until that is read.
		file = undefined;
		problem = '';
		wasGone = false;
		revealed = true;
		coveredAgain = false;
		void again();
	}

	// A text that was read again goes into the editor that is there.
	$effect(() => {
		if (shown === 'text') viewer?.update(file!.text);
	});

	// A file that was asked for from a terminal gets the keyboard, so that Escape and what is typed
	// next do not reach the program there. A covered one keeps its line until Show.
	$effect(() => {
		const jump = files.jump;
		if (jump?.path !== path || !file) return;
		if (shown === 'text') {
			if (!viewer) return;
			viewer.jump(jump.line, jump.column);
		} else {
			section?.focus();
			if (shown === 'covered') return;
		}
		files.jump = undefined;
	});

	/** Opens the search of the file. Returns false if there is no text to search. */
	export function search(): boolean {
		viewer?.search();
		return !!viewer;
	}

	const show = (node: HTMLElement) =>
		untrack(() => {
			const made = editor!.createViewer(node, {
				path,
				text: file!.text,
				scroll: files.fileScroll,
				onscroll: (scroll) => (files.fileScroll = scroll),
				// Files of another computer have no language support.
				language: files.computer
					? undefined
					: {
							enabled: () => supported,
							hover: async (at, byKey) => {
								if (byKey) language.answer = undefined;
								const result = await language.hover(at);
								// The mouse only passes over the text: nothing is said about what did not work.
								if (byKey && result) {
									if ('error' in result) language.answer = { text: result.error };
									else if (!result.text) language.answer = { text: t('There is no information about this place.') };
								}
								return result && 'text' in result ? result.text : '';
							},
							definition: (at) => void language.definition(at),
							dismiss: () => language.dismiss()
						}
			});
			viewer = made;
			return () => {
				viewer = undefined;
				made.destroy();
			};
		});

	// The editor measures its characters, which the settings can change.
	$effect(() => {
		void settings.current.font;
		void settings.current.fontSize;
		viewer?.view.requestMeasure();
	});
</script>

<section bind:this={section} aria-label={t('Content of {path}', { path: visibleName(path) })} tabindex="-1" class="flex h-full min-h-0 flex-col outline-hidden">
	<header class="flex h-8 shrink-0 items-center gap-1 border-b pr-1 pl-2 text-xs">
		<span class="min-w-0 flex-1 truncate" title={visibleName(path)}><FileName name={path} /></span>
		{#if supported}
			{#if waiting && language.asking}
				<Button
					variant="ghost"
					size="icon-xs"
					aria-label={t('Stop waiting for {server}', { server: serverName })}
					title={t('Waiting for {server}. The first load of a project can take a while. Click to stop waiting.', { server: serverName })}
					onclick={dismiss}
				>
					<LoaderIcon class="animate-spin" />
				</Button>
			{:else if waiting}
				<span class="flex size-6 shrink-0 items-center justify-center" title={t('Waiting for {server}. The first load of a project can take a while.', { server: serverName })}>
					<LoaderIcon class="size-3 animate-spin" aria-hidden="true" />
				</span>
			{/if}
			{#if language.problems}
				<Button
					variant="ghost"
					size="xs"
					class="gap-1 px-1 tabular-nums"
					aria-label={t('{total}. Show the list of errors and warnings', { total: total.text })}
					title={t('{total} (F8 goes to the next one)', { total: total.text })}
					onclick={() => viewer?.showProblems()}
				>
					{#if total.errors}<CircleXIcon class="text-destructive" />{total.errors}{/if}
					{#if total.warnings}<WarningIcon class="text-amber-600 dark:text-amber-400" />{total.warnings}{/if}
					{#if !total.errors && !total.warnings}<CircleCheckIcon />{total.notes || ''}{/if}
				</Button>
			{/if}
			<Button
				variant="ghost"
				size="icon-xs"
				aria-label={t('Go to definition')}
				title={t('Go to definition of what is at the cursor (F12, or Ctrl+click)')}
				onclick={() => {
					if (!viewer) return;
					viewer.view.focus();
					void language.definition(viewer.cursor());
				}}
			>
				<DefinitionIcon />
			</Button>
			<Button
				variant="ghost"
				size="icon-xs"
				aria-label={t('Show information')}
				title={t('Information about what is at the cursor (Ctrl+I)')}
				onclick={() => viewer?.describe()}
			>
				<InfoIcon />
			</Button>
		{/if}
		{#if shown === 'text'}
			<Button variant="ghost" size="icon-xs" aria-label={t('Find in file')} title={t('Find in file (Ctrl+F)')} onclick={search}>
				<SearchIcon />
			</Button>
		{/if}
		<OpenInButton {project} what="file" place={() => ({ path, folder: false, ...viewer?.place() })} />
		<Button variant="ghost" size="icon-xs" aria-label={t('Close file')} title={t('Close file')} onclick={onclose}><XIcon /></Button>
	</header>
	{#if error}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Description class="text-destructive wrap-anywhere" role="alert">{error}</Empty.Description>
			</Empty.Header>
			<Empty.Content><Button variant="outline" size="sm" onclick={again}>{t('Try again')}</Button></Empty.Content>
		</Empty.Root>
	{:else if !file}
		<p class="text-muted-foreground p-3 text-xs italic" role="status">{t('Loading…')}</p>
	{:else if shown === 'covered'}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Title class="wrap-anywhere">{t('{name} may contain secrets.', { name })}</Empty.Title>
				<Empty.Description>
					{#if coveredAgain}
						<!-- A failed read is taken for a file that was gone, and it can be the connection that failed. -->
						{files.computer ? t('It may have been replaced since you showed it.') : t('It has been replaced since you showed it.')}
					{/if}
					{t('Its content is not read until you press Show. This is only a guess from the name: other files can hold secrets too.')}
				</Empty.Description>
			</Empty.Header>
			<Empty.Content><Button size="sm" onclick={reveal}>{t('Show')}</Button></Empty.Content>
		</Empty.Root>
	{:else if shown === 'binary'}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Description>{t('This is a binary file of {size}. Only text can be shown.', { size: sizeText(file.size) })}</Empty.Description>
			</Empty.Header>
		</Empty.Root>
	{:else if shown === 'empty'}
		<Empty.Root class="p-3">
			<Empty.Header><Empty.Description>{t('This file is empty.')}</Empty.Description></Empty.Header>
		</Empty.Root>
	{:else}
		{#each notesOf(file) as note (note)}
			<p class="shrink-0 border-b bg-amber-500/10 px-2 py-1 text-xs" role="status">{note}</p>
		{/each}
		<div
			class="min-h-0 flex-1 overflow-hidden"
			style:font-family={fontFamily(settings.current.font)}
			style:font-size="{settings.current.fontSize}px"
			{@attach show}
		></div>
	{/if}
	<p class="sr-only" role="status">{waiting ? t('Waiting for {server}.', { server: serverName }) : ''}</p>
	{#if failure}
		<div class="bg-destructive/10 flex shrink-0 items-center gap-2 border-t px-2 py-1 text-xs">
			<p class="max-h-20 min-w-0 flex-1 overflow-y-auto wrap-anywhere" role="status">
				<!-- It can quote the project, so its hidden characters are marked. -->
				<FileName name={failure.replace(/\s+/g, ' ')} class="whitespace-pre-wrap" />
			</p>
			<Button variant="outline" size="xs" onclick={retry}>{t('Try again')}</Button>
		</div>
	{/if}
	{#if language.answer}
		{const answer = $derived(language.answer!)}
		<!-- Below the text as well. Paths are from the server, and shown as text. -->
		<div class="bg-card flex shrink-0 items-start gap-2 border-t py-1 pr-1 pl-2 text-xs">
			<div class="max-h-32 min-w-0 flex-1 overflow-y-auto wrap-anywhere">
				<p role="status"><FileName name={answer.text.replace(/\s+/g, ' ')} class="whitespace-pre-wrap" /></p>
				{#each answer.places ?? [] as place (`${place.path}:${place.line}:${place.column}`)}
					<Button
						variant="link"
						size="xs"
						class="h-auto max-w-full justify-start px-0 text-left whitespace-normal"
						onclick={() => files.openAt(place.path, place.line, place.column)}
					>
						<FileName name={place.path} class="whitespace-pre-wrap" />:{place.line}
					</Button>
				{/each}
				{#each answer.outside ?? [] as outside, i (i)}
					<p class="text-muted-foreground"><FileName name={outside} class="whitespace-pre-wrap" /></p>
				{/each}
			</div>
			<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss')} title={t('Dismiss')} onclick={dismiss}><XIcon /></Button>
		</div>
	{/if}
	{#if problem}
		<!-- Below the text, so that its lines stay where they are. -->
		<div class="bg-destructive/10 flex shrink-0 items-center gap-2 border-t px-2 py-1 text-xs">
			<p class="min-w-0 flex-1 wrap-anywhere" role="status">
				{#if shown === 'text'}{t('This is the content from before.')}{/if}
				{problem}
			</p>
			<Button variant="outline" size="xs" onclick={again}>{t('Try again')}</Button>
		</div>
	{/if}
</section>
