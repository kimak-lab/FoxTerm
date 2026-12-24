import { Events } from '@wailsio/runtime';
import { SvelteMap } from 'svelte/reactivity';
import { SessionService } from '../../bindings/foxterm';
import { Kind, Status, type Info, type Project, type StartOptions } from '../../bindings/foxterm/internal/session';
import { fit, rename, type Row } from '#lib/layout.ts';
import { place, type Place } from '#lib/order.ts';

export { Kind, Status, type Info, type Project };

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
	#moving = false;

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
			this.#update(e.data ?? []);
		});
		void SessionService.Projects().then((list) => {
			if (!fresh) this.list = list ?? [];
		});
		return off;
	}

	/** Takes over a new list. This window refers to terminals by name, so it has to follow renames. */
	#update(list: Project[]) {
		const before = new Map(this.list.flatMap((p) => (p.terminals ?? []).map((t) => [t.id, t.name] as const)));
		for (const p of list) {
			const names = new Map<string, string>();
			for (const t of p.terminals ?? []) {
				const old = before.get(t.id);
				if (old && old !== t.name) names.set(old, t.name);
			}
			if (!names.size) continue;
			const rows = this.#layouts.get(p.id);
			if (rows) this.#layouts.set(p.id, rename(rows, names));
			if (p.id === this.project?.id) {
				this.#name = names.get(this.#name ?? '') ?? this.#name;
				this.#maximized = names.get(this.#maximized ?? '') ?? this.#maximized;
			}
		}
		this.list = list;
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

	/** Moves a project in the list, on screen right away. Does nothing while an earlier move is being saved. */
	async move(id: string, to: Place) {
		if (this.#moving) return;
		this.#moving = true;
		// Until the user picks a project, the first one is on display. It has to stay there.
		this.#projectId = this.project?.id;
		this.list = place(this.list, id, to);
		try {
			await SessionService.MoveProject(id, to.before, to.pinned);
		} catch (e) {
			await SessionService.Projects().then((list) => this.#update(list ?? [])).catch(() => {});
			throw e;
		} finally {
			this.#moving = false;
		}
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
			// Read again when saving, because a terminal can be renamed in the meantime.
			setTimeout(() => void SessionService.SetLayout(id, this.#layouts.get(id) ?? rows).catch(() => {}), SAVE_DELAY)
		);
	}
}

export const projects = new Projects();

export function errorText(e: unknown) {
	return e instanceof Error ? e.message : String(e);
}
