/** What FoxTerm asks before it removes a worktree or its branch. */

import type { Branch, WorktreeList as List, WorktreeReport as Report } from '#lib/domain/types.ts';
import type { Detail, Question } from '#lib/domain/question.ts';

const detail = (label: string, list: List): Detail | undefined =>
	list.count ? { label, names: list.names ?? [], count: list.count } : undefined;

/** The question before a worktree is removed. It names everything that would be lost. */
export function removalQuestion(report: Report, run: () => Promise<unknown>): Question {
	const { worktree: w, running, closed } = report;
	const question: Question = { title: `Remove the worktree of branch ${w.branch}?`, description: '', action: 'Remove worktree', run };
	if (running?.length) {
		return { ...question, blocked: true, description: `Close the terminals that run in it first: ${running.join(', ')}.` };
	}
	if (report.locked) {
		return { ...question, blocked: true, description: `It is locked. Run "git worktree unlock" for ${w.path} first.` };
	}
	const details = [
		detail('Changes that are not committed', report.changed),
		detail('New files', report.untracked),
		detail('Ignored by Git, deleted too', report.ignored),
		detail('Marked so that Git does not show changes', report.hidden),
		detail('Commits on no branch, lost', report.detached),
		detail('Commits only on this branch, kept with it', report.commits),
		detail('May contain work that cannot be checked', report.unchecked),
		detail('Still there after an earlier removal', report.left)
	].filter((d) => d !== undefined);
	const lost = [report.changed, report.untracked, report.ignored, report.hidden, report.detached, report.unchecked].some((l) => l.count);
	let description: string;
	if (report.missing) {
		description = `The folder ${w.path} is already gone. This makes Git forget the worktree. The branch is kept.`;
	} else if (report.partial) {
		description = `An earlier removal did not finish. This deletes ${w.path} with what is still in it.`;
	} else {
		description = `This deletes ${w.path} and everything in it. The branch is kept.`;
		if (!lost) description += ' It has no uncommitted, new, or ignored files.';
	}
	if (closed?.length) {
		description += ` The terminals ${closed.join(', ')} stay, and open in the folder of the repository afterwards.`;
	}
	return { ...question, description, details };
}

/** The separate question about the branch of a removed worktree. */
export function branchQuestion(branch: Branch, run: () => Promise<unknown>): Question {
	const { count } = branch.commits;
	return {
		title: `Delete the branch ${branch.name} too?`,
		description: count
			? `The worktree is removed. The branch has ${count === 1 ? 'a commit' : `${count} commits`} that no other branch, remote, or tag has. Deleting the branch loses ${count === 1 ? 'it' : 'them'}.`
			: 'The worktree is removed. The branch has no commits that are only there.',
		details: count ? [{ label: 'Commits only on this branch', names: branch.commits.names ?? [], count }] : [],
		action: 'Delete branch',
		cancel: 'Keep branch',
		run
	};
}
