import { Events } from '@wailsio/runtime';
import { SvelteMap } from 'svelte/reactivity';
import { SessionService } from '../../bindings/ai-cli-interactive';
import { Kind, Status, type Info, type Project, type StartOptions } from '../../bindings/ai-cli-interactive/internal/session';
import { fit, type Row } from '#lib/layout.ts';

export { Kind, Status, type Info, type Project };

export const statusLabel: Record<Status, string> = {
	[Status.$zero]: '',
	[Status.Starting]: 'Starting',
	[Status.Idle]: 'Ready',
	[Status.Working]: 'Working',
	[Status.Question]: 'Asking',
	[Status.Permission]: 'Needs permission',
	[Status.Ended]: 'Ended',
	[Status.Running]: 'Shell',
	[Status.Saved]: 'Saved'
};

export const needsYou = (t: Info) => t.status === Status.Permission || t.status === Status.Question;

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
		{ value: 'manual', label: 'Always ask' },
		{ value: 'acceptEdits', label: 'Accept file edits automatically' },
		{ value: 'plan', label: 'Plan only' },
		{ value: 'auto', label: 'Auto, checked by a classifier' }
	],
	// Codex runs commands inside its sandbox without asking.
	[Kind.Codex]: [
		{ value: 'manual', label: 'Read only, ask for the rest' },
		{ value: 'acceptEdits', label: 'Edit and run in this folder, ask for the rest' },
		{ value: 'auto', label: 'Auto, checked by a classifier' }
	]
};

export const agentLabel = (t: Info) => agents[t.kind]?.label ?? 'The program';

const SAVE_DELAY = 300;

class Projects {
	list = $state.raw<Project[]>([]);
	#projectId = $state<string>();
	// Selected by name, because a terminal's ID changes every time it is reopened.
	#name = $state<string>();
	#maximized = $state<string>();
	// Layouts changed in this window. Newer than the ones sent by the app.
	#layouts = new SvelteMap<string, Row[]>();
	#saves = new Map<string, ReturnType<typeof setTimeout>>();

	/** The project on display. */
	project = $derived(this.list.find((p) => p.id === this.#projectId) ?? this.list[0]);
	terminals = $derived(this.project?.terminals ?? []);
	/** The terminal that receives typing. */
	current = $derived(this.terminals.find((t) => t.name === this.#name) ?? this.terminals[0]);
	maximized = $derived(this.terminals.find((t) => t.name === this.#maximized));
	rows = $derived(
		this.project ? fit(this.#layouts.get(this.project.id) ?? this.project.layout, this.terminals.map((t) => t.name)) : []
	);

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = Events.On('projects', (e) => {
			fresh = true;
			this.list = e.data ?? [];
		});
		void SessionService.Projects().then((list) => {
			if (!fresh) this.list = list ?? [];
		});
		return off;
	}

	show(projectId: string) {
		if (projectId === this.project?.id) return;
		this.#projectId = projectId;
		this.#name = this.#maximized = undefined;
	}

	select(t: Info) {
		this.show(t.projectId);
		this.#name = t.name;
		if (this.#maximized) this.#maximized = t.name;
	}

	toggleMaximized(t: Info) {
		this.select(t);
		this.#maximized = this.#maximized ? undefined : t.name;
	}

	async start(options: Omit<StartOptions, 'cwd'>) {
		const t = await SessionService.Start({ ...options, cwd: '' });
		this.select(t);
		return t;
	}

	/** Evens the grid out into two columns without changing the order. */
	even() {
		this.arrange(fit(null, this.rows.flatMap((r) => r.tiles.map((t) => t.name))));
	}

	/** Changes the layout of the project on display. */
	arrange(rows: Row[]) {
		const id = this.project?.id;
		if (!id) return;
		this.#layouts.set(id, rows);
		clearTimeout(this.#saves.get(id));
		this.#saves.set(
			id,
			setTimeout(() => void SessionService.SetLayout(id, rows).catch(() => {}), SAVE_DELAY)
		);
	}
}

export const projects = new Projects();

export function errorText(e: unknown) {
	return e instanceof Error ? e.message : String(e);
}
