<script lang="ts">
	import XIcon from '@lucide/svelte/icons/x';
	import { Button } from '#lib/components/ui/button/index.js';
	import { Connection, OrganizationsService, RemoteComputersService } from '#lib/infra/backend.ts';
	import { bots } from '#lib/state/bots.svelte.ts';
	import { browserUses } from '#lib/state/browser-uses.svelte.ts';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { follow } from '#lib/state/follow.svelte.ts';
	import { connectionLabel } from '#lib/state/labels.ts';
	import { silentText, timeLeft } from '#lib/domain/lock.ts';
	import { shortName } from '#lib/domain/sharing.ts';
	import { lock } from '#lib/state/lock.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { screenSharing } from '#lib/state/screen-sharing.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { wikiQuestions } from '#lib/state/wiki-questions.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	const computer = $derived(projects.computer);
</script>

<!-- The rows between the header and the terminals, and what only screen readers are told. -->
<p class="sr-only" aria-live="polite">{browserUses.announcement}</p>
<p class="sr-only" aria-live="polite">{follow.active ? t('{following}. Press Escape to stop.', { following: follow.text }) : follow.announcement}</p>
{#if screenSharing.error && !shell.away}
	<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{screenSharing.error}</p>
{/if}
{#if browserUses.error}
	<p class="text-destructive bg-destructive/10 border-b px-3 py-1 text-xs wrap-anywhere" role="alert">{browserUses.error}</p>
{/if}
<!-- Over the page, because a row would change the size of the terminals for a moment. -->
<div class="pointer-events-none fixed right-4 bottom-4 z-50 max-w-sm" role="status">
	{#if editors.message}<p class="bg-popover text-popover-foreground rounded-lg border px-3 py-2 text-xs shadow-md wrap-anywhere">{editors.message}</p>{/if}
</div>
{#if lock.now.until}
	<p class="border-b bg-amber-500/10 px-3 py-1 text-xs" role="status">
		{t(
			organizations.accounts.length === 1
				? '{silent}. FoxTerm keeps working for {time}, and then locks until it answers.'
				: '{silent}. FoxTerm keeps working for {time}, and then locks until one answers.',
			{ silent: silentText(organizations.accounts), time: timeLeft(lock.now.until as string, lock.clock) }
		)}
	</p>
{/if}
{#if shell.error}
	<div class="text-destructive bg-destructive/10 flex items-center gap-2 border-b py-1 pr-2 pl-3 text-xs" role="alert">
		<p class="min-w-0 flex-1 wrap-anywhere">{shell.error}</p>
		<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss error')} title={t('Dismiss')} onclick={() => (shell.error = '')}><XIcon /></Button>
	</div>
{/if}
<!-- Not a dialog by itself: the user could be typing, and the next Enter would let somebody in. -->
{#each organizations.requests as r (r.id)}
	<div class="flex items-center gap-2 border-b bg-amber-500/10 py-1 pr-2 pl-3 text-xs" role="status">
		<p class="min-w-0 flex-1 truncate" title={r.name}>{t('{name} wants to connect over the internet, from a new computer.', { name: shortName(r.name) })}</p>
		<Button variant="outline" size="xs" aria-label={t('Compare the code of {name}', { name: shortName(r.name) })} onclick={() => (organizations.comparing = r.id)}>{t('Compare the code…')}</Button>
	</div>
{/each}
{#each wikiQuestions.list as q (q.id)}
	<div class="flex items-center gap-2 border-b bg-blue-500/10 py-1 pr-2 pl-3 text-xs" role="status">
		<p class="min-w-0 flex-1 truncate" title={q.title}>
			{q.new
				? t('An agent wants to add the page {title} to the wiki of {organization}.', { title: q.title, organization: q.organization })
				: t('An agent wants to change the page {title} in the wiki of {organization}.', { title: q.title, organization: q.organization })}
		</p>
		<Button variant="outline" size="xs" aria-label={t('Review the change of {title}', { title: q.title })} onclick={() => (wikiQuestions.reviewing = q.id)}>{t('Review…')}</Button>
	</div>
{/each}
{#if bots.asking.length && !shell.botsOpen}
	<div class="flex items-center gap-2 border-b bg-amber-500/10 py-1 pr-2 pl-3 text-xs" role="status">
		<p class="min-w-0 flex-1 truncate">
			{bots.asking.length === 1 ? t('{name} needs your permission.', { name: bots.asking[0].name }) : t('{count} bots need your permission.', { count: bots.asking.length })}
		</p>
		<Button variant="outline" size="xs" onclick={() => bots.reveal()}>{t('Open')}</Button>
	</div>
{/if}
{#if shell.offered}
	<div class="flex items-center gap-2 border-b bg-blue-500/10 py-1 pr-2 pl-3 text-xs" role="status">
		<p class="min-w-0 flex-1 truncate">{t('An agent wants to show you the terminal {name}.', { name: shell.offered.name })}</p>
		<Button variant="outline" size="xs" onclick={() => void shell.showOffered()}>{t('Show')}</Button>
		<Button variant="ghost" size="icon-xs" aria-label={t('Dismiss')} title={t('Dismiss')} onclick={() => (shell.offered = undefined)}><XIcon /></Button>
	</div>
{/if}
<!-- The terminals send no size while the window follows someone, so this row changes none. -->
{#if follow.active}
	<div data-following class="flex items-center gap-2 border-b border-blue-500 bg-blue-500/10 py-1 pr-2 pl-3 text-xs">
		<p class="min-w-0 flex-1 truncate" title={follow.text}>{follow.text}</p>
		<Button
			variant="outline"
			size="xs"
			aria-label={t('Stop following {name}', { name: follow.name })}
			onclick={() => {
				follow.stop();
				shell.peopleButton?.focus();
			}}
		>
			{t('Stop')}
		</Button>
	</div>
{/if}
{#if computer && computer.status !== Connection.Online && !shell.away}
	<div class="flex items-center gap-2 border-b bg-amber-500/10 py-1 pr-2 pl-3 text-xs" role="status">
		<p class="min-w-0 flex-1">
			{computer.name}: {connectionLabel(computer.status).replace('…', '')}.
			{projects.owner ? t('What you see here is how it was before.') : t('The terminals keep running there. What you type now is not sent, also not later.')}
		</p>
		<Button variant="outline" size="xs" onclick={() => shell.attempt(() => (projects.owner ? OrganizationsService.RetryComputer(computer.id) : RemoteComputersService.Connect(computer.id)))}>{t('Connect now')}</Button>
	</div>
{/if}
