import type { CheckOverview, CheckResult, Info, Project } from './types.ts';
import { t, tn } from './i18n/index.ts';

// The check of a project: a command that tells by how it exits whether the work is good, see domain/checks.

/** What a session shows of its check. A result that an agent has worked after counts as none, but the user can still read it. */
export type Look = 'none' | 'running' | 'passed' | 'failed' | 'outdated' | 'timed-out' | 'canceled';

export const resultOf = (overview: CheckOverview, terminal: string) => (overview.results ?? []).find((r) => r.terminals?.includes(terminal));

export function look(result?: CheckResult): Look {
	const state = result ? `${result.state}` : '';
	if (!result || !state) return 'none';
	return state !== 'running' && result.stale ? 'outdated' : (state as Look);
}

export function lookLabel(of: Look): string {
	switch (of) {
		case 'running':
			return t('Checking');
		case 'passed':
			return t('Passed');
		case 'failed':
			return t('Failed|check');
		case 'outdated':
			return t('Outdated');
		case 'timed-out':
			return t('Took too long');
		case 'canceled':
			return t('Canceled');
	}
	return t('Not checked');
}

/** One or two sentences about a result. */
export function explain(result?: CheckResult): string {
	switch (look(result)) {
		case 'running':
			return result?.stale ? t('An agent is working in this folder, so the result will be outdated.') : t('The command is running.');
		case 'passed':
			return t('The command exited with 0.');
		case 'failed':
			return result!.code < 0 ? t('The command was ended by a signal.') : t('The command exited with {code}.', { code: result!.code });
		case 'outdated':
			return `${result?.state}` === 'passed'
				? t('It passed, but an agent has worked in this folder since then.')
				: t('It did not pass, but an agent has worked in this folder since then.');
		case 'timed-out':
			return t('The command took too long, so FoxTerm ended it. That says nothing about the work.');
		case 'canceled':
			return t('The check was canceled. That says nothing about the work.');
	}
	return t('The check has not run in this folder since FoxTerm was opened.');
}

/** How long a check took, such as "1:05". */
export function duration(result: CheckResult): string {
	const seconds = Math.max(0, Math.round((Date.parse(result.ended) - Date.parse(result.started)) / 1000));
	return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}

/** The names of the other sessions that a result is for too. */
export const sharedWith = (result: CheckResult | undefined, project: Project | undefined, terminal: string) =>
	(project?.terminals ?? []).filter((info: Info) => info.id !== terminal && result?.terminals?.includes(info.id)).map((info) => info.name);

/** How many sessions of a project show that their check has failed. */
export const failedIn = (overview: CheckOverview, project: Project) =>
	(project.terminals ?? []).filter((info: Info) => look(resultOf(overview, info.id)) === 'failed').length;

export const failedLabel = (count: number) => tn(count, 'The check failed in {count} session', 'The check failed in {count} sessions');
