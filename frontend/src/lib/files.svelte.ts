import type { StateEffect } from '@codemirror/state';
import { untrack } from 'svelte';
import { SvelteMap, SvelteSet } from 'svelte/reactivity';
import { SessionService } from '../../bindings/foxterm';
import type { File as FileData } from '../../bindings/foxterm/internal/files';
import { Connection, errorText, projects, type Project } from '#lib/projects.svelte.ts';
import { parentOf, shownFolders, type Folder } from '#lib/tree.ts';

const WIDTH_KEY = 'files-panel-width';
const DEFAULT_WIDTH = 35;

/** The data of the "files-changed" event. */
export interface FileChanges {
	projectId: string;
	/** gone tells that there is no folder or file to read at the path anymore. */
	changes: { path: string; folder: boolean; gone: boolean }[];
}

/** A folder of the tree. stale says why it could not be listed again, and shows what was listed before. */
type Listed = Folder & { stale?: string };

/** The files panel of one project. */
export class ProjectFiles {
	open: boolean;
	maximized: boolean;
	/** The key of the row of the tree where the keyboard is. */
	active = $state('');
	#file = $state<string>();
	/** Where the open file is scrolled to, as its viewer remembers it. */
	fileScroll?: StateEffect<unknown>;
	/**
	 * What was read last of the open file, to show if it cannot be read anymore. It is not kept for a
	 * file with a secret name.
	 */
	lastRead?: FileData;
	/** A file that was asked to be shown, at a line if there is one, until its viewer has done so. */
	jump = $state.raw<{ path: string; line?: number; column?: number }>();
	/** Set by the viewer of the open file: it has changed on disk, and gone tells that it was not there. */
	onfile?: (gone: boolean) => void;
	readonly folders = new SvelteMap<string, Listed>();
	readonly expanded = new SvelteSet<string>();
	scrollTop = 0;
	/** The panel has just been opened, so the keyboard goes there. */
	wantsFocus = false;

	/** The latest request for each folder, because answers can arrive in another order. */
	#requests = new Map<string, number>();
	/** The calls that list folders of another computer, which can take a while. */
	#calls = new Map<string, { cancel(): unknown }>();

	readonly projectId: string;
	readonly folder: string;

	constructor(projectId: string, folder: string, { open = false, maximized = false } = {}) {
		this.projectId = projectId;
		this.folder = folder;
		this.open = $state(open);
		this.maximized = $state(maximized);
	}

	/** The file that is open in the viewer, if any. */
	get file() {
		return this.#file;
	}

	set file(path: string | undefined) {
		if (path === this.#file) return;
		this.#file = path;
		this.fileScroll = undefined;
		this.lastRead = undefined;
		this.jump = undefined;
	}

	/** The other computer that has the project, if it is not this one. */
	get computer() {
		return projects.computerOf(this.projectId);
	}

	/** Why a folder on screen still shows what was listed before, if one does. */
	get stale(): string | undefined {
		for (const path of shownFolders(this.expanded)) {
			const stale = this.folders.get(path)?.stale;
			if (!stale) continue;
			// Not for a folder that is gone from the one around it: none of it is on screen.
			const name = path.slice(path.lastIndexOf('/') + 1);
			if (!path || this.folders.get(parentOf(path))?.entries?.some((e) => e.dir && e.name === name)) return stale;
		}
	}

	/** Opens a file, at a line and column counted from 1 if given, and moves the keyboard to it. */
	openAt(path: string, line?: number, column?: number) {
		this.active = path;
		this.file = path;
		this.jump = { path, line, column };
	}

	async load(path: string) {
		const computer = this.computer;
		// Nothing is asked of a computer that is not connected, so that nothing waits to be sent later.
		if (computer && computer.status !== Connection.Online) {
			untrack(() => {
				if (!this.folders.get(path)?.entries) this.folders.set(path, { error: `${computer.name} is not connected.` });
			});
			return;
		}
		const request = (this.#requests.get(path) ?? 0) + 1;
		this.#requests.set(path, request);
		// An earlier listing of another computer is not wanted anymore, and would hold up this one.
		this.#calls.get(path)?.cancel();
		// What was listed before stays on screen until the new list is there.
		untrack(() => {
			if (!this.folders.get(path)?.entries) this.folders.set(path, {});
		});
		let folder: Listed;
		try {
			// Watched first, so that no change after the listing is missed.
			await this.watch();
			if (this.#requests.get(path) !== request) return;
			const call = SessionService.ListFolder(this.projectId, path);
			if (computer) this.#calls.set(path, call);
			const list = await call;
			folder = { entries: list.entries ?? [], truncated: list.truncated };
		} catch (e) {
			const before = untrack(() => this.folders.get(path));
			// A change on disk is reported here, but not one on another computer. So what was listed of it
			// before stays, with the reason why it is not newer.
			folder = computer && before?.entries ? { ...before, stale: errorText(e) } : { error: errorText(e) };
		}
		if (this.#requests.get(path) === request) this.folders.set(path, folder);
	}

	/** Tells Go to watch what the panel shows of the project. Files of another computer are not watched. */
	watch(): Promise<void> {
		if (this.computer) return filesPanel.watch('', [], []);
		return filesPanel.watch(this.projectId, shownFolders(this.expanded), this.file === undefined ? [] : [this.file]);
	}

	/** Reads again what the panel shows, for a project of another computer. */
	reload() {
		this.refresh();
		this.onfile?.(false);
	}

	/** Takes in what has changed on disk. A file that is open is up to its viewer. */
	changed({ projectId, changes }: FileChanges) {
		if (projectId !== this.projectId) return;
		for (const { path, folder, gone } of changes) {
			if (folder) void this.load(path);
			else if (path === this.file) this.onfile?.(gone);
		}
	}

	/** Lists the project folder and the open folders again. */
	refresh() {
		untrack(() => {
			for (const path of ['', ...this.expanded]) void this.load(path);
		});
	}

	expand(path: string) {
		this.expanded.add(path);
		for (const p of this.expanded) {
			if (p === path || p.startsWith(`${path}/`)) void this.load(p);
		}
	}

	collapse(path: string) {
		this.expanded.delete(path);
	}
}

class FilesPanel {
	#projects = new Map<string, ProjectFiles>();
	/** The share of the space that the panel takes, in percent. Only this window needs it. */
	width = Number(localStorage.getItem(WIDTH_KEY)) || DEFAULT_WIDTH;
	/** The share of the panel that the tree takes while a file is open, in percent. */
	treeSize = 35;
	#watched = '';
	#watching = Promise.resolve();

	constructor() {
		// Go may still watch for a page that was here before this one was loaded again.
		void this.watch('', [], []);
	}

	/** The panel of a project. It starts over if the folder of the project has changed. */
	of({ id, path }: Pick<Project, 'id' | 'path'>): ProjectFiles {
		let files = this.#projects.get(id);
		if (files?.folder !== path) {
			files = new ProjectFiles(id, path, files);
			this.#projects.set(id, files);
		}
		return files;
	}

	/**
	 * Replaces what Go watches, and resolves once it does. Without a project, nothing is watched.
	 * The calls go one after the other, because Go may answer them in another order.
	 */
	watch(projectId: string, folders: string[], files: string[]): Promise<void> {
		const key = JSON.stringify([projectId, folders, files]);
		if (key !== this.#watched) {
			this.#watched = key;
			this.#watching = this.#watching.then(async () => {
				try {
					await SessionService.WatchFiles(projectId, folders, files);
				} catch {
					// The listing says what is wrong. The next call tries again.
					this.#watched = '';
				}
			});
		}
		return this.#watching;
	}

	resize(width: number) {
		this.width = width;
		localStorage.setItem(WIDTH_KEY, String(Math.round(width * 10) / 10));
	}
}

export const filesPanel = new FilesPanel();
