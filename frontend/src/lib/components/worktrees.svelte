<script lang="ts">
	import { WorktreeService } from '../../../bindings/foxterm';
	import type { Entry } from '../../../bindings/foxterm/internal/worktree';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText, type Project } from '#lib/projects.svelte.ts';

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
			<Dialog.Title>Worktrees of {project.name}</Dialog.Title>
			<Dialog.Description>
				Made with “In a new worktree” in a new terminal. Closing a terminal does not remove its worktree.
			</Dialog.Description>
		</Dialog.Header>
		{#if list && !list.length}
			<p class="text-muted-foreground text-sm">There are none.</p>
		{:else if list}
			<ul class="grid max-h-[50vh] min-w-0 gap-2 overflow-y-auto">
				{#each list as w (w.id)}
					<li class="flex min-w-0 items-center gap-2 rounded-md border p-2">
						<div class="min-w-0 flex-1 text-xs">
							<p class="truncate text-sm font-medium" title={w.branch}>{w.branch}</p>
							<p class="text-muted-foreground truncate font-mono" title={w.path}>{w.path}</p>
							<p class="text-muted-foreground truncate" title={w.repo}>From {w.repo}</p>
							{#if !w.project}<p>Its project was removed.</p>{/if}
							{#if w.missing}<p class="text-destructive">The folder is gone.</p>{/if}
							{#if w.terminals?.length}
								<p class="truncate">
									Terminals: {w.terminals.join(', ')}{w.running?.length ? ` (${w.running.length} running)` : ''}
								</p>
							{/if}
						</div>
						{#if w.missing}
							<Button variant="outline" size="xs" disabled={busy} aria-label="Make the folder of worktree {w.branch} again" onclick={() => restore(w.id)}>
								Create again
							</Button>
						{/if}
						<Button variant="outline" size="xs" disabled={busy} aria-label="Remove worktree {w.branch}" onclick={() => onremove(w.id)}>
							Remove…
						</Button>
					</li>
				{/each}
			</ul>
		{:else if !error}
			<p class="text-muted-foreground text-sm">Loading…</p>
		{/if}
		{#if error}<p class="text-destructive text-sm wrap-anywhere" role="alert">{error}</p>{/if}
		<Dialog.Footer>
			<Button variant="outline" onclick={onclose}>Close</Button>
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
