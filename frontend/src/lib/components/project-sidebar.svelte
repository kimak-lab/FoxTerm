<script lang="ts">
	import BotIcon from '@lucide/svelte/icons/bot';
	import UpdateIcon from '@lucide/svelte/icons/circle-arrow-up';
	import ChevronIcon from '@lucide/svelte/icons/chevron-right';
	import FolderIcon from '@lucide/svelte/icons/folder';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import SettingsIcon from '@lucide/svelte/icons/settings';
	import TerminalIcon from '@lucide/svelte/icons/square-terminal';
	import * as Collapsible from '#lib/components/ui/collapsible/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { Kind, needsYou, projects, statusColor, statusLabel, type Info, type Project } from '#lib/projects.svelte.ts';
	import { focusTerminal } from '#lib/terminal.ts';
	import { updates } from '#lib/update.svelte.ts';
	import { cn } from '#lib/utils.js';
	import logo from '../../../../build/logo.svg';

	interface Props {
		/** Whether the settings are shown instead of the terminals. */
		settingsOpen: boolean;
		onnewproject: () => void;
		onnewterminal: (p: Project) => void;
		onupdate: () => void;
	}

	let { settingsOpen = $bindable(), onnewproject, onnewterminal, onupdate }: Props = $props();

	const waiting = (p: Project) => p.terminals?.filter(needsYou).length ?? 0;

	function show(p: Project) {
		settingsOpen = false;
		projects.show(p.id);
	}

	function select(t: Info) {
		settingsOpen = false;
		projects.select(t);
		focusTerminal(t.id);
	}
</script>

<Sidebar.Root>
	<Sidebar.Header class="h-11 flex-row items-center border-b px-3">
		<img src={logo} alt="" class="size-5" />
		<h1 class="text-sm font-medium">Projects</h1>
	</Sidebar.Header>
	<Sidebar.Content>
		<Sidebar.Group>
			<Sidebar.Menu>
				{#each projects.list as p (p.id)}
					<Collapsible.Root open class="group/collapsible">
						<Sidebar.MenuItem>
							<Sidebar.MenuButton class="pr-14" isActive={!settingsOpen && p.id === projects.project?.id} title={p.path} onclick={() => show(p)}>
								<FolderIcon />
								<span class="truncate">{p.name}</span>
								{#if waiting(p)}
									<span class="ml-auto shrink-0 text-xs text-amber-600 dark:text-amber-400 group-data-[state=open]/collapsible:hidden">{waiting(p)} waiting</span>
								{/if}
							</Sidebar.MenuButton>
							<Sidebar.MenuAction class="right-7" aria-label="New terminal in {p.name}" title="New terminal" onclick={() => onnewterminal(p)}>
								<PlusIcon />
							</Sidebar.MenuAction>
							<Collapsible.Trigger>
								{#snippet child({ props })}
									<Sidebar.MenuAction {...props} aria-label="Toggle {p.name}">
										<ChevronIcon class="transition-transform group-data-[state=open]/collapsible:rotate-90" />
									</Sidebar.MenuAction>
								{/snippet}
							</Collapsible.Trigger>
							<Collapsible.Content>
								<Sidebar.MenuSub class="mr-0 pr-0">
									{#each p.terminals ?? [] as t (t.name)}
										<Sidebar.MenuSubItem>
											<Sidebar.MenuSubButton
												size="sm"
												isActive={!settingsOpen && p.id === projects.project?.id && t.name === projects.current?.name}
											>
												{#snippet child({ props })}
													<button {...props} class={cn(props.class as string, 'w-full')} onclick={() => select(t)}>
														{#if t.kind === Kind.Shell}<TerminalIcon />{:else}<BotIcon />{/if}
														<span class="truncate">{t.name}</span>
														<span class={cn('ml-auto shrink-0', statusColor(t))}>{statusLabel[t.status]}</span>
													</button>
												{/snippet}
											</Sidebar.MenuSubButton>
										</Sidebar.MenuSubItem>
									{:else}
										<li class="text-muted-foreground px-2 py-1 text-xs">No terminals yet</li>
									{/each}
								</Sidebar.MenuSub>
							</Collapsible.Content>
						</Sidebar.MenuItem>
					</Collapsible.Root>
				{/each}
			</Sidebar.Menu>
		</Sidebar.Group>
	</Sidebar.Content>
	<Sidebar.Footer>
		{#if updates.available}
			<Sidebar.MenuButton onclick={onupdate}><UpdateIcon /> Update to v{updates.available.version}</Sidebar.MenuButton>
		{/if}
		<Sidebar.MenuButton variant="outline" onclick={onnewproject}><PlusIcon /> New project</Sidebar.MenuButton>
		<Sidebar.MenuButton isActive={settingsOpen} onclick={() => (settingsOpen = true)}><SettingsIcon /> Settings</Sidebar.MenuButton>
	</Sidebar.Footer>
</Sidebar.Root>
