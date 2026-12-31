<script lang="ts">
	import CanceledIcon from '@lucide/svelte/icons/circle-slash';
	import FailedIcon from '@lucide/svelte/icons/circle-x';
	import NoneIcon from '@lucide/svelte/icons/circle-dashed';
	import OutdatedIcon from '@lucide/svelte/icons/history';
	import PassedIcon from '@lucide/svelte/icons/circle-check';
	import RunningIcon from '@lucide/svelte/icons/loader-circle';
	import TimeIcon from '@lucide/svelte/icons/timer-off';
	import { tick } from 'svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Popover from '#lib/components/ui/popover/index.js';
	import { duration, explain, look, lookLabel, sharedWith, type Look } from '#lib/domain/checks.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import type { Info } from '#lib/domain/types.ts';
	import { CheckService, Kind } from '#lib/infra/backend.ts';
	import { checks } from '#lib/state/checks.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';
	import { cn } from '#lib/utils.js';

	/** How often the output is read again while the check runs. */
	const EVERY = 1000;

	const icons = {
		none: NoneIcon, running: RunningIcon, passed: PassedIcon, failed: FailedIcon, outdated: OutdatedIcon, 'timed-out': TimeIcon, canceled: CanceledIcon
	} satisfies Record<Look, unknown>;
	const colors: Partial<Record<Look, string>> = {
		running: 'text-blue-600 dark:text-blue-400',
		passed: 'text-emerald-600 dark:text-emerald-400',
		failed: 'text-destructive',
		'timed-out': 'text-amber-600 dark:text-amber-400'
	};

	let { terminal: info }: { terminal: Info } = $props();

	let open = $state(false);
	let error = $state('');
	let busy = $state(false);
	let output = $state.raw<{ text: string; cut: boolean }>();
	let box = $state<HTMLElement>();

	const id = $derived(info.id);
	/** Sessions that an agent on another computer has opened have no check. */
	const settings = $derived(info.kind === Kind.Shell || info.origin ? undefined : checks.settings(info.projectId));
	const result = $derived(checks.of(id));
	const now = $derived(look(result));
	const Icon = $derived(icons[now]);
	const label = $derived(t('Check of {name}: {state}', { name: info.name, state: lookLabel(now) }));
	const project = $derived(projects.local.find((p) => p.id === info.projectId));
	const shared = $derived(sharedWith(result, project, id));

	async function read(terminal: string) {
		try {
			const next = await CheckService.Output(terminal);
			if (terminal !== id) return;
			// It stays at the end, unless the user has scrolled up to read something.
			const atEnd = !box || box.scrollHeight - box.scrollTop - box.clientHeight < 8;
			output = next;
			await tick();
			if (atEnd) box?.scrollTo({ top: box.scrollHeight });
		} catch (e) {
			error = errorText(e);
		}
	}

	$effect(() => {
		if (!open || !result) {
			output = undefined;
			return;
		}
		const terminal = id;
		void read(terminal);
		if (now !== 'running') return;
		const timer = setInterval(() => void read(terminal), EVERY);
		return () => clearInterval(timer);
	});

	async function act(what: () => Promise<unknown>) {
		busy = true;
		error = '';
		try {
			await what();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	function change() {
		open = false;
		if (project) shell.actions.check(project);
	}
</script>

{#if settings}
	<Popover.Root bind:open>
		<Popover.Trigger>
			{#snippet child({ props })}
				<Button {...props} variant="ghost" size="xs" class="px-1.5" aria-label={label} title={label}>
					<!-- The color is not on the button, which has one of its own while it is open. A result keeps its word in all but the
					narrowest tiles. -->
					<span class={cn('flex items-center gap-1', colors[now] ?? 'text-muted-foreground')}>
						<Icon class={cn(now === 'running' && 'motion-safe:animate-spin')} />
						<span class={now === 'none' ? '@max-md:hidden' : '@max-xs:hidden'}>{lookLabel(now)}</span>
					</span>
				</Button>
			{/snippet}
		</Popover.Trigger>
		<Popover.Content align="end" class="w-[min(36rem,calc(100vw-2rem))] gap-3 text-xs">
			<div class="flex items-center gap-2">
				<h3 class="text-sm font-medium">{t('Check')}</h3>
				<span class={cn('flex items-center gap-1', colors[now] ?? 'text-muted-foreground')} role="status"><Icon class={cn('size-3.5', now === 'running' && 'motion-safe:animate-spin')} />{lookLabel(now)}</span>
			</div>
			<code class="bg-muted rounded px-2 py-1 font-mono wrap-anywhere">{result?.command ?? settings.command}</code>
			<p class="text-muted-foreground">
				{explain(result)}
				{#if result && now !== 'running'}{t('Took {duration}.', { duration: duration(result) })}{/if}
				{#if shared.length}{t('Also for {names}, in the same folder.', { names: shared.join(', ') })}{/if}
			</p>
			{#if output}
				{#if output.text}
					{#if output.cut}<p class="text-muted-foreground">{t('Only the end is shown.')}</p>{/if}
					<!-- It can be scrolled with the keyboard. -->
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<pre bind:this={box} class="bg-muted/50 max-h-80 overflow-auto rounded border p-2 font-mono whitespace-pre-wrap wrap-anywhere select-text" tabindex="0" role="region" aria-label={t('Output of the check')}>{output.text}</pre>
				{:else if now !== 'running'}
					<p class="text-muted-foreground">{t('It has not written anything.')}</p>
				{/if}
			{/if}
			{#if error}<p class="text-destructive wrap-anywhere" role="alert">{error}</p>{/if}
			<div class="flex justify-end gap-2">
				<Button variant="ghost" size="sm" onclick={change}>{t('Change…')}</Button>
				{#if now === 'running'}
					<Button variant="outline" size="sm" disabled={busy} onclick={() => act(() => CheckService.Cancel(id))}>{t('Cancel check')}</Button>
				{:else}
					<Button size="sm" disabled={busy} onclick={() => act(() => CheckService.Run(id))}>{result ? t('Run again') : t('Run check')}</Button>
				{/if}
			</div>
		</Popover.Content>
	</Popover.Root>
{/if}
