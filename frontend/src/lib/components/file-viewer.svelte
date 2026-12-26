<script lang="ts">
	import SearchIcon from '@lucide/svelte/icons/search';
	import XIcon from '@lucide/svelte/icons/x';
	import { onMount, tick, untrack } from 'svelte';
	import { SessionService } from '../../../bindings/foxterm';
	import type { File as FileData } from '../../../bindings/foxterm/internal/files';
	import FileName from '#lib/components/file-name.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import type { Viewer } from '#lib/editor.ts';
	import type { ProjectFiles } from '#lib/files.svelte.ts';
	import { visibleName } from '#lib/names.ts';
	import { errorText } from '#lib/projects.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';
	import { fontFamily } from '#lib/terminal.ts';
	import { cutShort, notesOf, shownOf, sizeText, stillRevealed } from '#lib/viewer.ts';

	/** One file, for as long as it is shown: give another file another viewer. */
	let { files, path, onclose }: { files: ProjectFiles; path: string; onclose: () => void } = $props();

	/** How long to wait before reading again a file that seems to be only partly written. */
	const SETTLE = 400;

	let file = $state.raw<FileData>();
	let editor = $state.raw<typeof import('#lib/editor.ts')>();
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

	const shown = $derived(file && shownOf(file, revealed));
	const name = $derived(visibleName(path.slice(path.lastIndexOf('/') + 1)));

	onMount(() => {
		const changed = (gone: boolean) => {
			wasGone ||= gone;
			void load();
		};
		files.onfile = changed;
		void load();
		return () => {
			destroyed = true;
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

	/** Asks Go for the file, with the content of a secret one only if it is the one that was shown. */
	async function readFile(reveal: boolean, gone: boolean): Promise<FileData> {
		if (reveal) {
			// Looked at without the content first: the path may stand for another file by now.
			const facts = await SessionService.ReadFile(files.projectId, path, false);
			if (!stillRevealed(seen, facts, gone)) return facts;
		}
		return SessionService.ReadFile(files.projectId, path, reveal);
	}

	async function read() {
		const reveal = revealed;
		const gone = wasGone;
		wasGone = false;
		try {
			// Watched first, so that no change after the read is missed.
			await files.watch();
			let [next, module] = await Promise.all([readFile(reveal, gone), import('#lib/editor.ts')]);
			if (shown === 'text' && !next.binary && cutShort(file!.text, next.text)) {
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
			const module = kept && (await import('#lib/editor.ts').catch(() => undefined));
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
				onscroll: (scroll) => (files.fileScroll = scroll)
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

<section bind:this={section} aria-label="Content of {visibleName(path)}" tabindex="-1" class="flex h-full min-h-0 flex-col outline-hidden">
	<header class="flex h-8 shrink-0 items-center gap-1 border-b pr-1 pl-2 text-xs">
		<span class="min-w-0 flex-1 truncate" title={visibleName(path)}><FileName name={path} /></span>
		{#if shown === 'text'}
			<Button variant="ghost" size="icon-xs" aria-label="Find in file" title="Find in file (Ctrl+F)" onclick={search}>
				<SearchIcon />
			</Button>
		{/if}
		<Button variant="ghost" size="icon-xs" aria-label="Close file" title="Close file" onclick={onclose}><XIcon /></Button>
	</header>
	{#if error}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Description class="text-destructive wrap-anywhere" role="alert">{error}</Empty.Description>
			</Empty.Header>
			<Empty.Content><Button variant="outline" size="sm" onclick={again}>Try again</Button></Empty.Content>
		</Empty.Root>
	{:else if !file}
		<p class="text-muted-foreground p-3 text-xs italic" role="status">Loading…</p>
	{:else if shown === 'covered'}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Title class="wrap-anywhere">{name} may contain secrets.</Empty.Title>
				<Empty.Description>
					{#if coveredAgain}It has been replaced since you showed it.{/if}
					Its content is not read until you press Show. This is only a guess from the name: other files can hold secrets too.
				</Empty.Description>
			</Empty.Header>
			<Empty.Content><Button size="sm" onclick={reveal}>Show</Button></Empty.Content>
		</Empty.Root>
	{:else if shown === 'binary'}
		<Empty.Root class="p-3">
			<Empty.Header>
				<Empty.Description>This is a binary file of {sizeText(file.size)}. Only text can be shown.</Empty.Description>
			</Empty.Header>
		</Empty.Root>
	{:else if shown === 'empty'}
		<Empty.Root class="p-3">
			<Empty.Header><Empty.Description>This file is empty.</Empty.Description></Empty.Header>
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
	{#if problem}
		<!-- Below the text, so that its lines stay where they are. -->
		<div class="bg-destructive/10 flex shrink-0 items-center gap-2 border-t px-2 py-1 text-xs">
			<p class="min-w-0 flex-1 wrap-anywhere" role="status">
				{#if shown === 'text'}This is the content from before.{/if}
				{problem}
			</p>
			<Button variant="outline" size="xs" onclick={again}>Try again</Button>
		</div>
	{/if}
</section>
