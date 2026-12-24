import { Events } from '@wailsio/runtime';
import { SvelteMap } from 'svelte/reactivity';
import { SessionService } from '../../bindings/ai-cli-interactive';
import { Kind, Status, type Info, type Project, type StartOptions } from '../../bindings/ai-cli-interactive/internal/session';
import { fit, type Row } from '#lib/layout.ts';

export { Kind, Status, type Info, type Project };

export const statusLabel: Record<Status, string> = {
	[Status.$zero]: '',
	[Status.Starting]: 'Memulai',
	[Status.Idle]: 'Siap',
	[Status.Working]: 'Bekerja',
	[Status.Question]: 'Bertanya',
	[Status.Permission]: 'Butuh izin',
	[Status.Ended]: 'Berakhir',
	[Status.Running]: 'Shell',
	[Status.Saved]: 'Tersimpan'
};

export const needsYou = (t: Info) => t.status === Status.Permission || t.status === Status.Question;

export function statusColor(t: Info) {
	if (needsYou(t)) return 'text-amber-400';
	if (t.status === Status.Working) return 'text-blue-400';
	if (t.status === Status.Idle) return 'text-emerald-400';
	return 'text-muted-foreground';
}

const SAVE_DELAY = 300;

class Projects {
	list = $state.raw<Project[]>([]);
	#projectId = $state<string>();
	// Dipilih lewat nama, karena ID terminal berganti setiap kali dibuka lagi.
	#name = $state<string>();
	#maximized = $state<string>();
	// Susunan yang diubah di jendela ini. Lebih baru daripada yang dikirim aplikasi.
	#layouts = new SvelteMap<string, Row[]>();
	#saves = new Map<string, ReturnType<typeof setTimeout>>();

	/** Project yang tampil. */
	project = $derived(this.list.find((p) => p.id === this.#projectId) ?? this.list[0]);
	terminals = $derived(this.project?.terminals ?? []);
	/** Terminal yang menerima ketikan. */
	current = $derived(this.terminals.find((t) => t.name === this.#name) ?? this.terminals[0]);
	maximized = $derived(this.terminals.find((t) => t.name === this.#maximized));
	rows = $derived(
		this.project ? fit(this.#layouts.get(this.project.id) ?? this.project.layout, this.terminals.map((t) => t.name)) : []
	);

	/** Mengikuti perubahan dari aplikasi. Mengembalikan fungsi untuk berhenti. */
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

	/** Meratakan grid menjadi dua kolom tanpa mengubah urutannya. */
	even() {
		this.arrange(fit(null, this.rows.flatMap((r) => r.tiles.map((t) => t.name))));
	}

	/** Mengubah susunan project yang tampil. */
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
