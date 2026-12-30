<script lang="ts">
	import { WorktreeService } from '#lib/infra/backend.ts';
	import type { WorktreeEntry as Entry, Project } from '#lib/domain/types.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	interface Props {
		project: Project;
		onclose: () => void;
		/** Asks about removing the worktree with this ID. */
		onremove: (id: string) => void;
	}

	let { project, onclose, onremove }: Props = $props();

	let list = $state.raw<Entry[]>();
	let error = $state('');
	let busy = $state(false);

	async function load() {
		list = (await WorktreeService.List(project.id)) ?? [];
	}

	async function restore(id: string) {
		busy = true;
		error = '';
		try {
			await WorktreeService.Restore(id);
			await load();
		} catch (e) {
			error = errorText(e);
		} finally {
			busy = false;
		}
	}

	void load().catch((e) => (error = errorText(e)));
</script>

<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
	<Dialog.Content class="sm:max-w-lg">
		<Dialog.Header>
			<Dialog.Title>{t('Worktrees of {project}', { project: project.name })}</Dialog.Title>
			<Dialog.Description>
				{t('Made with “In a new worktree” in a new terminal. Closing a terminal does not remove its worktree.')}
			</Dialog.Description>
		</Dialog.Header>
		{#if list && !list.length}
			<p class="text-muted-foreground text-sm">{t('There are none.')}</p>
		{:else if list}
			<ul class="grid max-h-[50vh] min-w-0 gap-2 overflow-y-auto">
				{#each list as w (w.id)}
					<li class="flex min-w-0 items-center gap-2 rounded-md border p-2">
						<div class="min-w-0 flex-1 text-xs">
							<p class="truncate text-sm font-medium" title={w.branch}>{w.branch}</p>
							<p class="text-muted-foreground truncate font-mono" title={w.path}>{w.path}</p>
							<p class="text-muted-foreground truncate" title={w.repo}>{t('From {repo}', { repo: w.repo })}</p>
							{#if !w.project}<p>{t('Its project was removed.')}</p>{/if}
							{#if w.missing}<p class="text-destructive">{t('The folder is gone.')}</p>{/if}
							{#if w.terminals?.length}
								<p class="truncate">
									{w.running?.length
									? t('Terminals: {names} ({count} running)', { names: w.terminals.join(', '), count: w.running.length })
									: t('Terminals: {names}', { names: w.terminals.join(', ') })}
								</p>
							{/if}
						</div>
						{#if w.missing}
							<Button variant="outline" size="xs" disabled={busy} aria-label={t('Make the folder of worktree {branch} again', { branch: w.branch })} onclick={() => restore(w.id)}>
								{t('Create again')}
							</Button>
						{/if}
						<Button variant="outline" size="xs" disabled={busy} aria-label={t('Remove worktree {branch}', { branch: w.branch })} onclick={() => onremove(w.id)}>
							{t('Remove…')}
						</Button>
					</li>
				{/each}
			</ul>
		{:else if !error}
			<p class="text-muted-foreground text-sm">{t('Loading…')}</p>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<Dialog.Footer>
			<Button variant="outline" onclick={onclose}>{t('Close')}</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
