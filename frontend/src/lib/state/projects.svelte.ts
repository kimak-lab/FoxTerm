import { on } from '#lib/infra/events.ts';
import { SvelteMap } from 'svelte/reactivity';
import { OrganizationsService, RemoteComputersService, SessionService, Connection, Kind, Status } from '#lib/infra/backend.ts';
import type { Computer, Info, Project, StartOptions, TeamComputer } from '#lib/domain/types.ts';
import { keyOf, shownIn } from '#lib/domain/focus.ts';
import { carry, fit, keep, rename, type Kept, type Row } from '#lib/domain/layout.ts';
import { place, type Place } from '#lib/domain/order.ts';
import { turnedOn } from '#lib/domain/ports.ts';
import type { ProjectRole } from '#lib/domain/sharing.ts';
import { organizations } from '#lib/state/organizations.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

const SAVE_DELAY = 300;

/** Projects of other members of an organization have no folder here. */
const layoutKey = (p: Project) => p.path || p.id;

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
	/** The computers of other members of organizations, with what they share. See roleOf for what the user may do there. */
	team = $state.raw<TeamComputer[]>([]);
	/** The projects of all computers. */
	list = $derived([...this.local, ...[...this.computers, ...this.team].flatMap((c) => c.projects ?? [])]);
	#projectId = $state<string>();
	// Selected by name, because a terminal's ID changes every time it is reopened.
	#name = $state<string>();
	#maximized = $state<string>();
	// Layouts changed in this window. Newer than the ones sent by the app.
	#layouts = new SvelteMap<string, Row[]>();
	#saves = new Map<string, ReturnType<typeof setTimeout>>();
	#moving = false;
	/** The project that the user has left in each organization, to find it again there. */
	#left = new Map<string, string>();
	/** Set while the window follows someone: what it shows then is not what the user has chosen to see. */
	visiting = $state(false);

	/** The project on display. */
	project = $derived(
		this.list.find((p) => p.id === this.#projectId && (this.visiting || this.shown(p.id))) ?? this.list.find((p) => this.shown(p.id))
	);
	terminals = $derived(this.project?.terminals ?? []);
	/** The terminal that receives typing. */
	current = $derived(this.terminals.find((t) => t.name === this.#name) ?? this.terminals[0]);
	maximized = $derived(this.terminals.find((t) => t.name === this.#maximized));
	rows = $derived(this.project ? fit(this.#layout(this.project), this.terminals.map((t) => t.name)) : []);
	/** The computer that has the project on display, if it is another one. */
	computer = $derived(this.project && this.computerOf(this.project.id));
	/** Set if the project on display is one of somebody else. */
	owner = $derived(this.project && this.teamOf(this.project.id));

	#layout(p: Project) {
		const computer = this.computerOf(p.id);
		return this.#layouts.get(p.id) ?? (computer && storedLayouts(computer.id)[layoutKey(p)]) ?? p.layout;
	}

	/** The other computer that a project or terminal belongs to. Undefined for this one. */
	computerOf(id: string): Computer | undefined {
		return this.computers.find((c) => id.startsWith(`${c.id}:`)) ?? this.teamOf(id);
	}

	/** The computer of another member that a project or terminal belongs to. */
	teamOf(id: string) {
		return this.team.find((c) => id.startsWith(`${c.id}:`));
	}

	/** What the user may do in a project of another member, or with a terminal in it. Undefined for the user's own. */
	roleOf(id: string): ProjectRole | undefined {
		const owner = this.teamOf(id);
		if (!owner) return undefined;
		const p = owner.projects?.find((p) => p.id === id || p.terminals?.some((t) => t.id === id));
		return (p && (owner.roles?.[p.id] as string as ProjectRole)) || 'viewer';
	}

	/** Whether the user may type in the terminals of a project, and open and close them. */
	mayType(id: string) {
		return (this.roleOf(id) ?? 'full') === 'full';
	}

	/** " on" and the name of the other computer that a project or terminal belongs to. Empty for this one. */
	on(id: string) {
		const computer = this.computerOf(id);
		return computer ? t(' on {computer}', { computer: computer.name }) : '';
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

	/** The organization that a project or terminal belongs to. The user's own other computers know of none. */
	organizationOf(id: string) {
		return this.teamOf(id) ?? (id.includes(':') ? undefined : organizations.homeOf(id));
	}

	/** Whether a project is in the list now. Others belong to an organization that the user does not look at. */
	shown(projectId: string) {
		return shownIn(organizations.focus, this.organizationOf(projectId));
	}

	/** The projects of the same computer that are in the list now, to arrange them. The others keep their order. */
	shownSiblings(id: string) {
		return this.siblings(id).filter((p) => this.shown(p.id));
	}

	/** Shows only what belongs to one organization, by its key. All terminals keep running. See organizations.choose for keep. */
	focusOn(key: string, keep = true) {
		const left = this.project?.id;
		if (left) this.#left.set(keyOf(organizations.focus), left);
		organizations.choose(key, keep);
		if (left && this.shown(left)) return;
		const back = this.list.find((p) => p.id === this.#left.get(key));
		if (back && this.shown(back.id)) this.show(back.id);
	}

	/** Looks at the organization of a project that is not in the list now. */
	reveal(projectId: string) {
		if (!this.shown(projectId)) this.focusOn(keyOf(this.organizationOf(projectId)));
	}

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		let freshComputers = false;
		let freshTeam = false;
		const offs = [
			on('projects', (e) => {
				fresh = true;
				this.#setLocal(e.data ?? []);
			}),
			on('remote-computers', (e) => {
				freshComputers = true;
				this.#setComputers(e.data ?? []);
			}),
			on('org-computers', (e) => {
				freshTeam = true;
				this.#setTeam(e.data ?? []);
			}),
			on('organization-shown', (e) => this.focusOn(keyOf(e.data), false))
		];
		void SessionService.Projects().then((list) => {
			if (!fresh) this.local = list ?? [];
		});
		void RemoteComputersService.List().then((list) => {
			if (!freshComputers) this.computers = list ?? [];
		});
		void OrganizationsService.Computers().then((list) => {
			if (!freshTeam) this.team = list ?? [];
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

	#setTeam(list: TeamComputer[]) {
		this.#follow(list.flatMap((c) => c.projects ?? []));
		this.team = list;
	}

	/** This window refers to terminals by name, so it has to follow renames in a new list. */
	#follow(list: Project[]) {
		const before = new Map(this.list.flatMap((p) => (p.terminals ?? []).map((t) => [t.id, t.name] as const)));
		const folders = new Map(this.list.map((p) => [p.id, layoutKey(p)]));
		for (const p of list) {
			const names = new Map<string, string>();
			for (const t of p.terminals ?? []) {
				const old = before.get(t.id);
				if (old && old !== t.name) names.set(old, t.name);
			}
			const computer = this.computerOf(p.id);
			if (computer) storeLayouts(computer.id, carry(storedLayouts(computer.id), folders.get(p.id) ?? layoutKey(p), layoutKey(p), names));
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
		if (computer && project && !visiting) storeLayouts(computer.id, keep(storedLayouts(computer.id), layoutKey(project), rows));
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
		if (p) storeLayouts(computer.id, { ...storedLayouts(computer.id), [layoutKey(p)]: rows });
	}

	async removeComputer(id: string) {
		await RemoteComputersService.Remove(id);
		localStorage.removeItem(layoutsKey(id));
	}
}

export const projects = new Projects();
