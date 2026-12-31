import { Connection, Kind, Status } from '#lib/infra/backend.ts';
import type { Info, Project } from '#lib/domain/types.ts';
import { t, type Key } from '#lib/domain/i18n/index.ts';

const statusKeys: Record<Status, Key | null> = {
	[Status.$zero]: null,
	[Status.Starting]: 'Starting',
	[Status.Idle]: 'Ready',
	[Status.Working]: 'Working',
	[Status.Question]: 'Asking',
	[Status.Permission]: 'Needs permission',
	[Status.Confirm]: 'Confirm sending',
	[Status.Ended]: 'Ended',
	[Status.Running]: 'Shell',
	[Status.Saved]: 'Saved'
};

export function statusLabel(status: Status) {
	const key = statusKeys[status];
	return key ? t(key) : '';
}

export const needsYou = (t: Info) => t.status === Status.Permission || t.status === Status.Question || t.status === Status.Confirm;

/** The terminals from an earlier run that have not been reopened yet. */
export const savedTerminals = (p?: Project) => p?.terminals?.filter((t) => t.status === Status.Saved) ?? [];

export function statusColor(t: Info) {
	if (needsYou(t)) return 'text-amber-600 dark:text-amber-400';
	if (t.status === Status.Working) return 'text-blue-600 dark:text-blue-400';
	if (t.status === Status.Idle) return 'text-emerald-600 dark:text-emerald-400';
	return 'text-muted-foreground';
}

/** The AI CLIs, by terminal type. A shell is not one of them. */
export const agents: Partial<Record<Kind, { label: string; resume: string }>> = {
	[Kind.Claude]: { label: 'Claude Code', resume: 'claude --resume' },
	[Kind.Codex]: { label: 'Codex', resume: 'codex resume' }
};

const modes: Partial<Record<string, { value: string; label: Key }[]>> = {
	[Kind.Claude]: [
		{ value: 'default', label: 'Default, from your Claude Code settings' },
		{ value: 'manual', label: 'Always ask' },
		{ value: 'acceptEdits', label: 'Accept file edits automatically' },
		{ value: 'plan', label: 'Plan only' },
		{ value: 'auto', label: 'Auto, checked by a classifier' }
	],
	// Except with its own config, Codex runs commands inside its sandbox without asking.
	[Kind.Codex]: [
		{ value: 'default', label: 'Default, from your Codex config' },
		{ value: 'manual', label: 'Read only, ask for the rest' },
		{ value: 'acceptEdits', label: 'Edit and run in this folder, ask for the rest' },
		{ value: 'auto', label: 'Auto, checked by a classifier' }
	]
};

/** The permission modes the user can choose, for a terminal type. */
export const permissionModes = (kind: string) => modes[kind]?.map(({ value, label }) => ({ value, label: t(label) }));

/** What the button says that opens a saved or ended terminal again. */
export const openLabel = (info: Info) => (info.resumable ? t('Continue conversation') : t('Reopen'));

/** The command that continues the conversation outside of the app, as in session.Info.ResumeCommand. "" if there is none. */
export function resumeCommand(info: Info) {
	const agent = agents[info.kind];
	return agent && info.resumable && info.sessionId ? `${agent.resume} ${info.sessionId}` : '';
}

export const agentLabel = (info: Info) => agents[info.kind]?.label ?? t('The program');

const connectionKeys: Record<Connection, Key | null> = {
	[Connection.$zero]: null,
	[Connection.Connecting]: 'Connecting…',
	[Connection.Online]: 'Connected',
	[Connection.Waiting]: 'Offline',
	[Connection.Stopped]: 'Not connected'
};

export function connectionLabel(connection: Connection) {
	const key = connectionKeys[connection];
	return key ? t(key) : '';
}
