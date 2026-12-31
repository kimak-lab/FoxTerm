<script lang="ts">
	import EyeIcon from '@lucide/svelte/icons/eye';
	import DraftIcon from '@lucide/svelte/icons/pen-line';
	import ScreenIcon from '@lucide/svelte/icons/monitor';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import UserIcon from '@lucide/svelte/icons/user';
	import { Connection, OrganizationsService } from '#lib/infra/backend.ts';
	import type { Info, Project, TeamComputer } from '#lib/domain/types.ts';
	import KindIcon from '#lib/components/common/kind-icon.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import TerminalMenu from '#lib/components/terminal/terminal-menu.svelte';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { projectRoleName, teamName, wayLabel } from '#lib/domain/sharing.ts';
	import { connectionLabel, statusColor, statusLabel } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { cn } from '#lib/utils.js';
	import MatchCode from './match-code.svelte';
	import { t, tm } from '#lib/domain/i18n/index.ts';

	/** What somebody else shares, with only what they let the user do there. */
	interface Props {
		computer: TeamComputer;
		settingsOpen: boolean;
		onshow: (p: Project) => void;
		onselect: (t: Info) => void;
		onnew: (p: Project) => void;
	}

	let { computer: c, settingsOpen, onshow, onselect, onnew }: Props = $props();

	const online = $derived(c.status === Connection.Online);
	const name = $derived(teamName(c));
</script>

<Sidebar.Group role="group" aria-label={t('Shared by {name}', { name })} class="border-t">
	<div class="flex items-center gap-1 pl-2 text-xs">
		<UserIcon class="text-muted-foreground size-3.5 shrink-0" />
		<h2 class="min-w-0 truncate font-medium" title={t('{name}, in {organization}', { name: c.email ? `${name} (${c.email})` : name, organization: c.organization })}>{name}</h2>
		<span class={cn('ml-1 min-w-0 flex-1 truncate', online ? 'text-emerald-600 dark:text-emerald-400' : 'text-muted-foreground')} role="status">
			{connectionLabel(c.checking ? Connection.Connecting : c.status)}
		</span>
		{#if c.screen.watch}
			<Button
				variant="ghost"
				size="icon-xs"
				disabled={!online}
				aria-label={t('Open screen of {name}', { name })}
				title={c.screen.control ? t('Open screen') : t('Watch the screen')}
				onclick={() => shell.attempt(() => OrganizationsService.OpenScreen(c.id))}
			>
				<ScreenIcon />
			</Button>
		{/if}
	</div>
	{#if online}
		<p class="text-muted-foreground px-2 pt-0.5 pl-7 text-xs">{wayLabel(c)}</p>
	{/if}
	{#if c.checking}
		{const checking = $derived(c.checking)}
		<div class="mx-2 my-1 grid gap-1.5 rounded-lg border px-2 py-2 text-xs" role="status">
			<p>
				{#if checking.confirm}
					{c.relayed ? t('This is the first time over the internet.') : t('You get more here than this computer has had before.')}
					{c.person
						? t('Call {name}, or ask in another way that you trust, whether their FoxTerm shows the same code:', { name: c.person })
						: t('Call the owner, or ask in another way that you trust, whether their FoxTerm shows the same code:')}
				{:else}
					{c.person ? t('{name} has to let this computer in. Their FoxTerm shows the same code:', { name: c.person }) : t('The owner has to let this computer in. Their FoxTerm shows the same code:')}
				{/if}
			</p>
			<MatchCode code={checking.code} class="text-lg" />
			{#if checking.confirm}
				<Button variant="outline" size="xs" class="justify-self-start" onclick={() => shell.attempt(() => OrganizationsService.ConfirmCode(c.id, checking.code))}>{t('The codes are the same')}</Button>
			{:else}
				<p class="text-muted-foreground">{c.person ? t('Waiting for {name}…', { name: c.person }) : t('Waiting for the owner…')}</p>
			{/if}
		</div>
	{:else if !online && c.message}
		<div class="grid gap-1.5 px-2 pt-1 pb-2 text-xs">
			<p class="text-muted-foreground line-clamp-6 whitespace-pre-line wrap-anywhere" title={tm(c.message)}>{tm(c.message)}</p>
			<div class="flex gap-1.5">
				{#if c.otherKey}
					<Button variant="outline" size="xs" onclick={() => shell.askTrust(c)}>{t('Trust the new key…')}</Button>
				{:else}
					<Button variant="outline" size="xs" onclick={() => shell.attempt(() => OrganizationsService.RetryComputer(c.id))}>{t('Connect now')}</Button>
				{/if}
			</div>
		</div>
	{/if}
	<Sidebar.Menu class={cn(!online && 'opacity-60')}>
		{#each c.projects ?? [] as p (p.id)}
			{const role = $derived(projects.roleOf(p.id))}
			<Sidebar.MenuItem>
				<Sidebar.MenuButton isActive={!settingsOpen && p.id === projects.project?.id} title="{p.name}: {projectRoleName(role)}" onclick={() => onshow(p)}>
					{#if role === 'full'}<TerminalIcon />{:else if role === 'proposer'}<DraftIcon />{:else}<EyeIcon />{/if}
					<span class="truncate">{p.name}</span><span class="sr-only">, {projectRoleName(role)}</span>
				</Sidebar.MenuButton>
				{#if role === 'full' && online}
					<Sidebar.MenuAction aria-label={t('New terminal in {name}', { name: p.name })} title={t('New terminal')} onclick={() => onnew(p)}><PlusIcon /></Sidebar.MenuAction>
				{/if}
				<Sidebar.MenuSub class="mr-0 pr-0">
					{#each p.terminals ?? [] as info (info.id)}
						<Sidebar.MenuSubItem>
							<TerminalMenu terminal={info}>
								{#snippet trigger({ props: menu })}
									<Sidebar.MenuSubButton
										{...menu}
										class={cn(menu.class as string, 'data-open:bg-sidebar-accent')}
										size="sm"
										isActive={!settingsOpen && p.id === projects.project?.id && info.name === projects.current?.name}
									>
										{#snippet child({ props })}
											<button {...props} class={cn(props.class as string, 'w-full')} onclick={() => onselect(info)}>
												<KindIcon kind={info.kind} named />
												<span class="truncate">{info.name}</span>
												<span class={cn('ml-auto shrink-0', statusColor(info))}>{statusLabel(info.status)}</span>
											</button>
										{/snippet}
									</Sidebar.MenuSubButton>
								{/snippet}
							</TerminalMenu>
						</Sidebar.MenuSubItem>
					{:else}
						<li class="text-muted-foreground px-2 py-1 text-xs">{t('No terminals yet')}</li>
					{/each}
				</Sidebar.MenuSub>
			</Sidebar.MenuItem>
		{/each}
	</Sidebar.Menu>
</Sidebar.Group>
