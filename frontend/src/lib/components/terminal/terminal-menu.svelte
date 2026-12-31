<script lang="ts">
	import AnswerIcon from '@lucide/svelte/icons/message-square-text';
	import CloseIcon from '@lucide/svelte/icons/x';
	import CommandIcon from '@lucide/svelte/icons/square-terminal';
	import CopyIcon from '@lucide/svelte/icons/copy';
	import MaximizeIcon from '@lucide/svelte/icons/maximize-2';
	import MinimizeIcon from '@lucide/svelte/icons/minimize-2';
	import PencilIcon from '@lucide/svelte/icons/pencil';
	import PlayIcon from '@lucide/svelte/icons/play';
	import type { Snippet } from 'svelte';
	import { asksForMenu, openMenu } from '#lib/components/common/context-menu-key.ts';
	import * as ContextMenu from '#lib/components/ui/context-menu/index.js';
	import { t } from '#lib/domain/i18n/index.ts';
	import type { Info } from '#lib/domain/types.ts';
	import { Status } from '#lib/infra/backend.ts';
	import { openLabel, resumeCommand } from '#lib/state/labels.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { focusTerminal } from '#lib/state/terminal.ts';

	interface Props {
		terminal: Info;
		/** The element that opens the menu. It must be focusable, because it gets the focus back. */
		trigger: Snippet<[{ props: Record<string, unknown> }]>;
	}

	let { terminal: info, trigger }: Props = $props();

	const full = $derived(projects.mayType(info.id));
	const closed = $derived(info.status === Status.Saved || info.status === Status.Ended);
	const maximized = $derived(projects.maximized?.id === info.id);
	/** Another computer has no operation for it. */
	const renamable = $derived(!projects.computerOf(info.id));
	const command = $derived(projects.teamOf(info.id) ? '' : resumeCommand(info));
	/** The terminal that gets the focus when the menu closes, instead of the element that opened it. */
	let next: string | undefined;

	function onkeydown(e: KeyboardEvent) {
		if (!asksForMenu(e)) return;
		e.preventDefault();
		openMenu(e.currentTarget as HTMLElement);
	}

	function maximize() {
		shell.maximize(info);
		// There is nothing to type in before it is opened again.
		if (info.status !== Status.Saved) next = info.id;
	}

	function onCloseAutoFocus(e: Event) {
		if (!next) return;
		e.preventDefault();
		focusTerminal(next);
		next = undefined;
	}
</script>

<ContextMenu.Root>
	<!-- By default, the trigger is skipped by Tab and does not get the focus back. -->
	<ContextMenu.Trigger tabindex={0} {onkeydown} child={trigger} />
	<!-- On Windows, releasing the Menu key also sends a contextmenu event, to the menu that it has just opened. -->
	<ContextMenu.Content class="min-w-44" aria-label={t('Terminal {name}', { name: info.name })} oncontextmenu={(e) => e.preventDefault()} {onCloseAutoFocus}>
		{#if closed && full}
			<ContextMenu.Item onSelect={() => shell.openTerminal(info)}><PlayIcon /> {openLabel(info)}</ContextMenu.Item>
		{/if}
		<ContextMenu.Item onSelect={maximize}>
			{#if maximized}<MinimizeIcon /> {t('Back to grid')}{:else}<MaximizeIcon /> {t('Maximize')}{/if}
		</ContextMenu.Item>
		{#if renamable}
			<ContextMenu.Item onSelect={() => (shell.renamingTerminal = info)}><PencilIcon /> {t('Rename…')}</ContextMenu.Item>
		{/if}
		{#if info.lastMessage || command || info.cwd}<ContextMenu.Separator />{/if}
		{#if info.lastMessage}
			<ContextMenu.Item onSelect={() => shell.copy(info.lastMessage)}><AnswerIcon /> {t('Copy last answer')}</ContextMenu.Item>
		{/if}
		{#if command}
			<ContextMenu.Item onSelect={() => shell.copy(command)}><CommandIcon /> {t('Copy resume command')}</ContextMenu.Item>
		{/if}
		{#if info.cwd}
			<ContextMenu.Item onSelect={() => shell.copy(info.cwd)}><CopyIcon /> {t('Copy path')}</ContextMenu.Item>
		{/if}
		{#if full}
			<ContextMenu.Separator />
			<ContextMenu.Item variant="destructive" onSelect={() => shell.askClose(info)}><CloseIcon /> {t('Close terminal…')}</ContextMenu.Item>
		{/if}
	</ContextMenu.Content>
</ContextMenu.Root>
