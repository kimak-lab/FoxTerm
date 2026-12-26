import { Events } from '@wailsio/runtime';
import { SvelteMap } from 'svelte/reactivity';
import { RemoteComputersService, SessionService } from '../../bindings/foxterm';
import { Status as Connection, type State as Computer } from '../../bindings/foxterm/internal/remote/client';
import { Kind, Status, type Info, type Project, type StartOptions } from '../../bindings/foxterm/internal/session';
import { carry, fit, keep, rename, type Kept, type Row } from '#lib/layout.ts';
import { place, type Place } from '#lib/order.ts';
import { turnedOn } from '#lib/ports.ts';

export { Connection, Kind, Status, type Computer, type Info, type Project };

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

const SAVE_DELAY = 300;

/**
 * The layouts of projects on another computer, by folder. Only this window needs them: the other
 * computer has its own. A project gets another ID when the app there starts again.
 */
const layoutsKey = (computerId: string) => `layouts-${computerId}`;

function storedLayouts(computerId: string): Kept {
	try {
		return JSON.parse(localStorage.getItem(layoutsKey(computerId)) ?? '{}');
	} catch {
		return {};
	}
}

function storeLayouts(computerId: string, layouts: Kept | undefined) {
	if (layouts) localStorage.setItem(layoutsKey(computerId), JSON.stringify(layouts));
}

class Projects {
	/** The projects of this computer. */
	local = $state.raw<Project[]>([]);
	/** The other computers that the user has added, with the projects they have, or had when they were last connected. */
	computers = $state.raw<Computer[]>([]);
	/** The projects of all computers. */
	list = $derived([...this.local, ...this.computers.flatMap((c) => c.projects ?? [])]);
	#projectId = $state<string>();
	// Selected by name, because a terminal's ID changes every time it is reopened.
	#name = $state<string>();
	#maximized = $state<string>();
	// Layouts changed in this window. Newer than the ones sent by the app.
	#layouts = new SvelteMap<string, Row[]>();
	#saves = new Map<string, ReturnType<typeof setTimeout>>();
	#moving = false;
	/** Set while the window follows someone: what it shows then is not what the user has chosen to see. */
	visiting = $state(false);

	/** The project on display. */
	project = $derived(this.list.find((p) => p.id === this.#projectId) ?? this.list[0]);
	terminals = $derived(this.project?.terminals ?? []);
	/** The terminal that receives typing. */
	current = $derived(this.terminals.find((t) => t.name === this.#name) ?? this.terminals[0]);
	maximized = $derived(this.terminals.find((t) => t.name === this.#maximized));
	rows = $derived(this.project ? fit(this.#layout(this.project), this.terminals.map((t) => t.name)) : []);
	/** The computer that has the project on display, if it is another one. */
	computer = $derived(this.project && this.computerOf(this.project.id));

	#layout(p: Project) {
		const computer = this.computerOf(p.id);
		return this.#layouts.get(p.id) ?? (computer && storedLayouts(computer.id)[p.path]) ?? p.layout;
	}

	/** The other computer that a project or terminal belongs to. Undefined for this one. */
	computerOf(id: string) {
		return this.computers.find((c) => id.startsWith(`${c.id}:`));
	}

	/** " on" and the name of the other computer that a project or terminal belongs to. Empty for this one. */
	on(id: string) {
		const computer = this.computerOf(id);
		return computer ? ` on ${computer.name}` : '';
	}

	/** The ports of a project of another computer that are on, or that were turned off for a reason. */
	portStates(projectId: string) {
		return this.computerOf(projectId)?.ports?.filter((p) => p.projectId === projectId) ?? [];
	}

	/** How many ports of a project the user has turned on. */
	portsOn(projectId: string) {
		return this.portStates(projectId).filter(turnedOn).length;
	}

	/** The projects of the same computer. */
	siblings(id: string) {
		return this.computerOf(id)?.projects ?? (id.includes(':') ? [] : this.local);
	}

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		let freshComputers = false;
		const offs = [
			Events.On('projects', (e) => {
				fresh = true;
				this.#setLocal(e.data ?? []);
			}),
			Events.On('remote-computers', (e) => {
				freshComputers = true;
				this.#setComputers(e.data ?? []);
			})
		];
		void SessionService.Projects().then((list) => {
			if (!fresh) this.local = list ?? [];
		});
		void RemoteComputersService.List().then((list) => {
			if (!freshComputers) this.computers = list ?? [];
		});
		$effect(() => this.#keepLayout());
		return () => offs.forEach((off) => off());
	}

	#setLocal(list: Project[]) {
		this.#follow(list);
		this.local = list;
	}

	#setComputers(list: Computer[]) {
		this.#follow(list.flatMap((c) => c.projects ?? []));
		this.computers = list;
	}

	/** This window refers to terminals by name, so it has to follow renames in a new list. */
	#follow(list: Project[]) {
		const before = new Map(this.list.flatMap((p) => (p.terminals ?? []).map((t) => [t.id, t.name] as const)));
		const folders = new Map(this.list.map((p) => [p.id, p.path]));
		for (const p of list) {
			const names = new Map<string, string>();
			for (const t of p.terminals ?? []) {
				const old = before.get(t.id);
				if (old && old !== t.name) names.set(old, t.name);
			}
			const computer = this.computerOf(p.id);
			if (computer) storeLayouts(computer.id, carry(storedLayouts(computer.id), folders.get(p.id) ?? p.path, p.path, names));
			if (!names.size) continue;
			const rows = this.#layouts.get(p.id);
			if (rows) this.#layouts.set(p.id, rename(rows, names));
			if (p.id === this.project?.id) {
				this.#name = names.get(this.#name ?? '') ?? this.#name;
				this.#maximized = names.get(this.#maximized ?? '') ?? this.#maximized;
			}
		}
	}

	/**
	 * Keeps the layout that a project of another computer is shown with for the first time. Without it, the tiles of
	 * this window would move when the user arranges that project on the other computer.
	 */
	#keepLayout() {
		const { computer, project, rows, visiting } = this;
		if (computer && project && !visiting) storeLayouts(computer.id, keep(storedLayouts(computer.id), project.path, rows));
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

	/** Puts a terminal of the project on display over the grid, or none. */
	maximize(name: string | undefined) {
		this.#maximized = name;
	}

	/** Moves a project in the list, on screen right away. Does nothing while an earlier move is being saved. */
	async move(id: string, to: Place) {
		if (this.#moving) return;
		this.#moving = true;
		// Until the user picks a project, the first one is on display. It has to stay there.
		this.#projectId = this.project?.id;
		const computer = this.computerOf(id);
		const moved = place(this.siblings(id), id, to);
		if (computer) this.computers = this.computers.map((c) => (c === computer ? { ...c, projects: moved } : c));
		else this.local = moved;
		try {
			await SessionService.MoveProject(id, to.before, to.pinned);
		} catch (e) {
			await SessionService.Projects().then((list) => this.#setLocal(list ?? [])).catch(() => {});
			await RemoteComputersService.List().then((list) => this.#setComputers(list ?? [])).catch(() => {});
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
			setTimeout(() => this.#saveLayout(id, this.#layouts.get(id) ?? rows), SAVE_DELAY)
		);
	}

	#saveLayout(id: string, rows: Row[]) {
		const computer = this.computerOf(id);
		if (!computer) return void SessionService.SetLayout(id, rows).catch(() => {});
		const p = computer.projects?.find((p) => p.id === id);
		if (p) storeLayouts(computer.id, { ...storedLayouts(computer.id), [p.path]: rows });
	}

	async removeComputer(id: string) {
		await RemoteComputersService.Remove(id);
		localStorage.removeItem(layoutsKey(id));
	}
}

export const projects = new Projects();

export function errorText(e: unknown) {
	return e instanceof Error ? e.message : String(e);
}
