import { Connection, Kind, Status } from '#lib/infra/backend.ts';
import type { Info, Project } from '#lib/domain/types.ts';

export const statusLabel: Record<Status, string> = {
	[Status.$zero]: '',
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

/** The permission modes the user can choose, by terminal type. */
export const permissionModes: Partial<Record<string, { value: string; label: string }[]>> = {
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

export const agentLabel = (t: Info) => agents[t.kind]?.label ?? 'The program';

export const connectionLabel: Record<Connection, string> = {
	[Connection.$zero]: '',
	[Connection.Connecting]: 'Connecting…',
	[Connection.Online]: 'Connected',
	[Connection.Waiting]: 'Offline',
	[Connection.Stopped]: 'Not connected'
};
