<script lang="ts">
	import { WorktreeService } from '#lib/infra/backend.ts';
	import Confirm from '#lib/components/common/confirm.svelte';
	import type { Question } from '#lib/domain/question.ts';
	import * as Dialog from '#lib/components/ui/dialog/index.js';
	import { errorText } from '#lib/domain/errors.ts';
	import { branchQuestion, removalQuestion } from '#lib/domain/worktrees.ts';
	import { t } from '#lib/domain/i18n/index.ts';

	/** Asks before it removes a worktree of this computer, and then about its branch. */
	let { id, onclose }: { id: string; onclose: () => void } = $props();

	let question = $state.raw<Question>();
	/** The one that follows when the current one closes. */
	let next: Question | undefined;
	let error = $state('');

	async function ask(problem = ''): Promise<Question> {
		const report = await WorktreeService.Check(id);
		return { ...removalQuestion(report, () => remove(report.seen)), problem };
	}

	async function remove(seen: string) {
		let branch;
		try {
			branch = await WorktreeService.Remove(id, seen);
		} catch (e) {
			// What would be lost can be different now, so it is looked at and asked again.
			next = await ask(errorText(e));
			return;
		}
		if (branch) {
			const tip = branch.tip;
			next = branchQuestion(branch, () => WorktreeService.DeleteBranch(id, tip));
		}
	}

	function closed() {
		if (!next) return onclose();
		question = next;
		next = undefined;
	}

	// svelte-ignore state_referenced_locally
	void ask().then(
		(q) => (question = q),
		(e) => (error = errorText(e))
	);
</script>

{#if question}
	{#key question}<Confirm {question} onclose={closed} />{/key}
{:else}
	<Dialog.Root open onOpenChange={(open) => !open && onclose()}>
		<Dialog.Content class="sm:max-w-md">
			<Dialog.Header>
				<Dialog.Title>{t('Remove worktree')}</Dialog.Title>
				<Dialog.Description class="wrap-anywhere">
					{#if error}<span class="text-destructive" role="alert">{error}</span>{:else}{t('Looking at what is in it…')}{/if}
				</Dialog.Description>
			</Dialog.Header>
		</Dialog.Content>
	</Dialog.Root>
{/if}
