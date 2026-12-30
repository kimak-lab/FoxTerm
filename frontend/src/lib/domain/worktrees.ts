/** What FoxTerm asks before it removes a worktree or its branch. */

import type { Branch, WorktreeList as List, WorktreeReport as Report } from '#lib/domain/types.ts';
import type { Detail, Question } from '#lib/domain/question.ts';
import { t, tn } from './i18n/index.ts';

const detail = (label: string, list: List): Detail | undefined =>
	list.count ? { label, names: list.names ?? [], count: list.count } : undefined;

/** The question before a worktree is removed. It names everything that would be lost. */
export function removalQuestion(report: Report, run: () => Promise<unknown>): Question {
	const { worktree: w, running, closed } = report;
	const question: Question = { title: t('Remove the worktree of branch {branch}?', { branch: w.branch }), description: '', action: t('Remove worktree'), run };
	if (running?.length) {
		return { ...question, blocked: true, description: t('Close the terminals that run in it first: {names}.', { names: running.join(', ') }) };
	}
	if (report.locked) {
		return { ...question, blocked: true, description: t('It is locked. Run "git worktree unlock" for {path} first.', { path: w.path }) };
	}
	const details = [
		detail(t('Changes that are not committed'), report.changed),
		detail(t('New files'), report.untracked),
		detail(t('Ignored by Git, deleted too'), report.ignored),
		detail(t('Marked so that Git does not show changes'), report.hidden),
		detail(t('Commits on no branch, lost'), report.detached),
		detail(t('Commits only on this branch, kept with it'), report.commits),
		detail(t('May contain work that cannot be checked'), report.unchecked),
		detail(t('Still there after an earlier removal'), report.left)
	].filter((d) => d !== undefined);
	const lost = [report.changed, report.untracked, report.ignored, report.hidden, report.detached, report.unchecked].some((l) => l.count);
	let description: string;
	if (report.missing) {
		description = t('The folder {path} is already gone. This makes Git forget the worktree. The branch is kept.', { path: w.path });
	} else if (report.partial) {
		description = t('An earlier removal did not finish. This deletes {path} with what is still in it.', { path: w.path });
	} else {
		description = t('This deletes {path} and everything in it. The branch is kept.', { path: w.path });
		if (!lost) description += ` ${t('It has no uncommitted, new, or ignored files.')}`;
	}
	if (closed?.length) {
		description += ` ${t('The terminals {names} stay, and open in the folder of the repository afterwards.', { names: closed.join(', ') })}`;
	}
	return { ...question, description, details };
}

/** The separate question about the branch of a removed worktree. */
export function branchQuestion(branch: Branch, run: () => Promise<unknown>): Question {
	const { count } = branch.commits;
	return {
		title: t('Delete the branch {name} too?', { name: branch.name }),
		description: count
			? tn(
					count,
					'The worktree is removed. The branch has a commit that no other branch, remote, or tag has. Deleting the branch loses it.',
					'The worktree is removed. The branch has {count} commits that no other branch, remote, or tag has. Deleting the branch loses them.'
				)
			: t('The worktree is removed. The branch has no commits that are only there.'),
		details: count ? [{ label: t('Commits only on this branch'), names: branch.commits.names ?? [], count }] : [],
		action: t('Delete branch'),
		cancel: t('Keep branch'),
		run
	};
}
