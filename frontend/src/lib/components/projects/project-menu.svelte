<script lang="ts">
	import { keyOf, labelOf } from '#lib/domain/focus.ts';
	import { step, togglePin } from '#lib/domain/order.ts';
	import type { Project } from '#lib/domain/types.ts';
	import type { ProjectActions } from '#lib/state/shell.svelte.ts';
	import DownIcon from '@lucide/svelte/icons/arrow-down';
	import UpIcon from '@lucide/svelte/icons/arrow-up';
	import BellIcon from '@lucide/svelte/icons/bell';
	import OrganizationIcon from '@lucide/svelte/icons/building-2';
	import BellOffIcon from '@lucide/svelte/icons/bell-off';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import FolderInputIcon from '@lucide/svelte/icons/folder-input';
	import FolderOpenIcon from '@lucide/svelte/icons/folder-open';
	import GitBranchIcon from '@lucide/svelte/icons/git-branch';
	import CheckIcon from '@lucide/svelte/icons/list-checks';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PinIcon from '@lucide/svelte/icons/pin';
	import UnpinIcon from '@lucide/svelte/icons/pin-off';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import ShareIcon from '@lucide/svelte/icons/share-2';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import type { Snippet } from 'svelte';
	import { asksForMenu, openMenu } from '#lib/components/common/context-menu-key.ts';
	import OpenInMenu from '#lib/components/editors/open-in-menu.svelte';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import { wholeProject } from '#lib/domain/editors.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { savedTerminals } from '#lib/state/labels.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		project: Project;
		actions: ProjectActions;
		/** The element that opens the menu. It must be focusable, because it gets the focus back. */
		trigger: Snippet<[{ props: Record<string, unknown> }]>;
	}

	let { project, actions, trigger }: Props = $props();

	const saved = $derived(savedTerminals(project).length);
	const muted = $derived(settings.muted(project.id));
	const siblings = $derived(projects.shownSiblings(project.id));
	const home = $derived(organizations.homeOf(project.id));
	const toggled = $derived(togglePin(siblings, project.id));
	const up = $derived(step(siblings, project.id, -1));
	const down = $derived(step(siblings, project.id, 1));

	function onkeydown(e: KeyboardEvent) {
		if (!asksForMenu(e)) return;
		e.preventDefault();
		openMenu(e.currentTarget as HTMLElement);
	}
</script>

<ContextMenu.Root>
	<!-- By default, the trigger is skipped by Tab and does not get the focus back. -->
	<ContextMenu.Trigger tabindex={0} {onkeydown} child={trigger} />
	<!-- On Windows, releasing the Menu key also sends a contextmenu event, to the menu that it has just opened. -->
	<ContextMenu.Content class="min-w-44" aria-label={t('Project {project}', { project: project.name })} oncontextmenu={(e) => e.preventDefault()}>
		<ContextMenu.Item onSelect={() => actions.newTerminal(project)}><PlusIcon /> {t('New terminal…')}</ContextMenu.Item>
		<ContextMenu.Item disabled={!saved} onSelect={() => actions.openAll(project)}><PlayIcon /> {t('Open all ({count})', { count: saved })}</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => toggled && actions.move(project, toggled)}>
			{#if project.pinned}<UnpinIcon /> {t('Unpin')}{:else}<PinIcon /> {t('Pin')}{/if}
		</ContextMenu.Item>
		<ContextMenu.Item disabled={!up} onSelect={() => up && actions.move(project, up)}>
			<UpIcon /> {t('Move up')} <ContextMenu.Shortcut>Alt+↑</ContextMenu.Shortcut>
		</ContextMenu.Item>
		<ContextMenu.Item disabled={!down} onSelect={() => down && actions.move(project, down)}>
			<DownIcon /> {t('Move down')} <ContextMenu.Shortcut>Alt+↓</ContextMenu.Shortcut>
		</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => actions.mute(project, !muted)}>
			{#if muted}<BellIcon /> {t('Unmute notifications')}{:else}<BellOffIcon /> {t('Mute notifications')}{/if}
		</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item onSelect={() => actions.rename(project)}><PencilIcon /> {t('Rename…')}</ContextMenu.Item>
		<ContextMenu.Item onSelect={() => actions.changeFolder(project)}><FolderInputIcon /> {t('Change folder…')}</ContextMenu.Item>
		<ContextMenu.Separator />
		<OpenInMenu {project} place={wholeProject} />
		{#if !projects.computerOf(project.id)}
			<ContextMenu.Item onSelect={() => actions.share(project)}><ShareIcon /> {t('Share…')}</ContextMenu.Item>
			{#if organizations.memberships.length > 1}
				<ContextMenu.Sub>
					<ContextMenu.SubTrigger><OrganizationIcon /> {t('Organization')}</ContextMenu.SubTrigger>
					<ContextMenu.SubContent class="max-w-72">
						<ContextMenu.RadioGroup value={keyOf(home)} onValueChange={(key) => actions.moveTo(project, organizations.memberships.find((m) => keyOf(m) === key)!)}>
							{#each organizations.memberships as m (keyOf(m))}
								{const label = $derived(labelOf(m, organizations.memberships))}
								<ContextMenu.RadioItem value={keyOf(m)} closeOnSelect><span class="min-w-0 truncate" title={label}>{label}</span></ContextMenu.RadioItem>
							{/each}
						</ContextMenu.RadioGroup>
						<ContextMenu.Separator />
						<ContextMenu.Item onSelect={() => actions.moveSeveral(project)}>{t('Move projects…')}</ContextMenu.Item>
					</ContextMenu.SubContent>
				</ContextMenu.Sub>
			{/if}
		{/if}
		{#if !projects.computerOf(project.id)}
			<ContextMenu.Item onSelect={() => actions.openFolder(project)}><FolderOpenIcon /> {t('Open folder')}</ContextMenu.Item>
			<ContextMenu.Item onSelect={() => actions.worktrees(project)}><GitBranchIcon /> {t('Worktrees…')}</ContextMenu.Item>
			<ContextMenu.Item onSelect={() => actions.check(project)}><CheckIcon /> {t('Check…')}</ContextMenu.Item>
		{/if}
		<ContextMenu.Item onSelect={() => actions.copyPath(project)}><CopyIcon /> {t('Copy path')}</ContextMenu.Item>
		<ContextMenu.Separator />
		<ContextMenu.Item variant="destructive" onSelect={() => actions.remove(project)}><TrashIcon /> {t('Remove project…')}</ContextMenu.Item>
	</ContextMenu.Content>
</ContextMenu.Root>
