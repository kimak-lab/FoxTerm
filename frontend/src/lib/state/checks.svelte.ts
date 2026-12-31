import { CheckService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';
import { failedIn, resultOf } from '#lib/domain/checks.ts';
import type { CheckOverview, Project } from '#lib/domain/types.ts';

/** The checks of the projects of this computer. Those of other computers are not known here. */
class Checks {
	#overview = $state.raw<CheckOverview>({ projects: {}, results: [] });

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = on('checks', (e) => {
			fresh = true;
			this.#overview = e.data;
		});
		void CheckService.Overview().then((overview) => {
			if (!fresh) this.#overview = overview;
		});
		return off;
	}

	/** The check that the user has set for a project, if any. */
	settings(projectId: string) {
		return this.#overview.projects?.[projectId];
	}

	/** The last check in the folder of a session. */
	of(terminalId: string) {
		return resultOf(this.#overview, terminalId);
	}

	failedIn(project: Project) {
		return failedIn(this.#overview, project);
	}
}

export const checks = new Checks();
