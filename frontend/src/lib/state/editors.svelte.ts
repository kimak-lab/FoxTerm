import { installed, lastUsed, type Place } from '#lib/domain/editors.ts';
import type { Editor, Project } from '#lib/domain/types.ts';
import { EditorService } from '#lib/infra/backend.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import { settings } from '#lib/state/settings.svelte.ts';
import { shell } from '#lib/state/shell.svelte.ts';

/** How long the message stays after an editor was started. Its window takes a moment to appear. */
const MESSAGE_TIME = 3000;

class Editors {
	/** All editors that the app knows. The ones that are not on this computer have no path. */
	list = $state.raw<Editor[]>([]);
	installed = $derived(installed(this.list));
	/** Says that an editor is being opened, but not that it worked: what goes wrong over ssh only shows there. */
	message = $state('');
	#messages = 0;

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
		const id = ++this.#messages;
		this.message = `Opening ${project.name}${projects.on(project.id)} in ${editor.name}…`;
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
