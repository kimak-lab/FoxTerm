<script lang="ts">
	import CopyIcon from '@lucide/svelte/icons/copy';
	import { Button } from '#lib/components/ui/button/index.js';
	import type { Token } from '#lib/domain/markdown.ts';
	import { codePoint, HIDDEN_CHARS } from '#lib/domain/viewer.ts';
	import { colorize } from '#lib/infra/markdown.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	let { text, language }: { text: string; language: string } = $props();

	const colors: Record<string, string> = {
		comment: 'text-muted-foreground',
		keyword: 'text-purple-700 dark:text-purple-300',
		string: 'text-emerald-700 dark:text-emerald-300',
		number: 'text-amber-700 dark:text-amber-300',
		name: 'text-blue-700 dark:text-blue-300',
		type: 'text-cyan-700 dark:text-cyan-300',
		property: 'text-red-700 dark:text-red-300'
	};

	let tokens = $state.raw<{ of: string; list: Token[] }>();
	$effect(() => {
		const [of, name] = [text, language];
		colorize(of, name)
			.then((list) => (tokens = list && { of, list }))
			.catch(() => {});
	});
	const shown = $derived(tokens?.of === text ? tokens.list : [{ text }]);

	/** What cannot be seen could make code look like something else. */
	const visible = (s: string) => s.replace(HIDDEN_CHARS, (c) => `[${codePoint(c.codePointAt(0)!)}]`);

	// Pasted into a terminal, such a character could do something.
	const copy = () => shell.copy(text.replace(/[^\P{C}\n\t]/gu, ''));
</script>

<div class="group/code relative">
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<pre class="bg-muted/60 overflow-x-auto rounded-md border p-3 font-mono text-xs leading-relaxed" role="region" aria-label={t('Code')} tabindex="0">{#each shown as token, n (n)}<span class={token.kind && colors[token.kind]}>{visible(token.text)}</span>{/each}</pre>
	<Button
		variant="outline"
		size="icon-xs"
		class="absolute top-2 right-2 opacity-0 group-hover/code:opacity-100 focus-visible:opacity-100"
		aria-label={t('Copy code')}
		title={t('Copy')}
		onclick={copy}><CopyIcon /></Button
	>
</div>
