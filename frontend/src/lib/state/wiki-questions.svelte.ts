import type { WikiQuestion } from '#lib/domain/types.ts';
import { WikiService } from '#lib/infra/backend.ts';
import { on } from '#lib/infra/events.ts';

/** The changes of pages that agents wait for the user to agree to. */
class WikiQuestions {
	list = $state.raw<WikiQuestion[]>([]);
	/** The ID of the one that the user looks at now. */
	reviewing = $state('');
	current = $derived(this.list.find((q) => q.id === this.reviewing));

	#latest = 0;

	connect() {
		void this.#load();
		// Also when FoxTerm is not locked anymore.
		const offs = [on('wiki-questions', () => void this.#load()), on('organizations', () => void this.#load())];
		return () => {
			for (const off of offs) off();
		};
	}

	async #load() {
		const turn = ++this.#latest;
		// While FoxTerm is locked, there are none.
		const list = await WikiService.Questions().catch(() => []);
		if (turn === this.#latest) this.list = list ?? [];
	}
}

export const wikiQuestions = new WikiQuestions();
