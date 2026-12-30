import { editorsWarning, installed, lastUsed, type Place } from '#lib/domain/editors.ts';
import type { Computer, Editor, EditorConnections, Project } from '#lib/domain/types.ts';
import { EditorService, RemoteComputersService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import { settings } from '#lib/state/settings.svelte.ts';
import { shell } from '#lib/state/shell.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** How long the message stays after an editor was started. Its window takes a moment to appear. */
const MESSAGE_TIME = 3000;

class Editors {
	/** All editors that the app knows. The ones that are not on this computer have no path. */
	list = $state.raw<Editor[]>([]);
	installed = $derived(installed(this.list));
	/** Says that an editor is being opened, but not that it worked: what goes wrong after that only shows there. */
	message = $state('');
	#messages = 0;
	#state = $state.raw<EditorConnections>();
	/** The editors that are connected to other computers. */
	connections = $derived(this.#state?.connections ?? []);
	/** Editors that want to connect, and that the user has not just opened from here. */
	questions = $derived(this.#state?.questions ?? []);

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = on('editors', (e) => {
			fresh = true;
			this.#state = e.data;
		});
		void RemoteComputersService.Editors().then((state) => {
			if (!fresh) this.#state = state;
		});
		return off;
	}

	/** Looks for the editors again, because one can be installed while the app is open. */
	async load() {
		try {
			this.list = (await EditorService.List()) ?? [];
		} catch {
			// What was found before stays.
		}
	}

	/** The editor that was used last for projects of the same computer, if it is still there. */
	last(project: Project) {
		return lastUsed(this.list, settings.current.editors.last, projects.computerOf(project.id)?.id ?? '');
	}

	open(editor: Editor, project: Project, place: Place) {
		const computer = projects.computerOf(project.id);
		if (computer && !computer.editors) {
			this.askTurnOn(computer, () => this.#open(editor, project, place));
			return;
		}
		return this.#open(editor, project, place);
	}

	/** Asks whether editors may open projects of another computer. */
	askTurnOn(computer: Computer, then?: () => unknown) {
		shell.question = {
			title: t('Let editors open projects of {computer}?', { computer: computer.name }),
			description: editorsWarning(computer.name),
			action: t('Turn on editors'),
			run: async () => {
				await RemoteComputersService.SetEditors(computer.id, true);
				void then?.();
			}
		};
	}

	#open(editor: Editor, project: Project, place: Place) {
		const id = ++this.#messages;
		const computer = projects.computerOf(project.id)?.name;
		const names = { project: project.name, editor: editor.name };
		this.message = computer !== undefined ? t('Opening {project} on {computer} in {editor}…', { ...names, computer }) : t('Opening {project} in {editor}…', names);
		return shell.attempt(async () => {
			let shown = 0;
			try {
				await EditorService.Open({
					editor: editor.id,
					projectId: project.id,
					path: place.path,
					folder: place.folder,
					line: place.line ?? 0,
					column: place.column ?? 0
				});
				shown = MESSAGE_TIME;
			} finally {
				setTimeout(() => {
					if (id === this.#messages) this.message = '';
				}, shown);
			}
		});
	}

	/** Shows where the user can choose the programs. */
	choosePrograms() {
		shell.settingsOpen = true;
	}
}

export const editors = new Editors();
