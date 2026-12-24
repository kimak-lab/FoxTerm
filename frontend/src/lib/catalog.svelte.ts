import { SettingsService } from '../../bindings/ai-cli-interactive';
import { Kind } from '../../bindings/ai-cli-interactive/internal/session';
import { errorText } from '#lib/projects.svelte.ts';

export interface Option {
	value: string;
	label: string;
	description?: string;
	/** Shows the label in this font. */
	font?: string;
}

/** How long a list is used before it is loaded again. */
const FRESH = 10 * 60_000;

/** A list of choices from outside the app. It is loaded when it is first needed. */
class Catalog {
	options = $state.raw<Option[]>([]);
	loading = $state(false);
	error = $state('');
	#fetch: () => Promise<Option[]>;
	#loadedAt = -Infinity;
	#latest = 0;

	constructor(fetch: () => Promise<Option[]>) {
		this.#fetch = fetch;
	}

	/** Loads the list if it is missing or old. Until then the old list stays in use. */
	load() {
		if (!this.loading && performance.now() - this.#loadedAt > FRESH) void this.reload();
	}

	async reload() {
		const turn = ++this.#latest;
		this.loading = true;
		this.error = '';
		try {
			const options = await this.#fetch();
			if (turn !== this.#latest) return;
			this.options = options;
			this.#loadedAt = performance.now();
		} catch (e) {
			if (turn !== this.#latest) return;
			// The list may belong to a program that is no longer used.
			this.options = [];
			this.#loadedAt = -Infinity;
			this.error = errorText(e);
		}
		this.loading = false;
	}
}

export type { Catalog };

export const fonts = new Catalog(async () =>
	((await SettingsService.Fonts()) ?? []).map((name) => ({ value: name, label: name, font: name }))
);

const modelsOf = (kind: Kind) =>
	new Catalog(async () =>
		((await SettingsService.Models(kind)) ?? []).map((m) => ({ value: m.id, label: m.label || m.id, description: m.description }))
	);

/** The models that each AI CLI offers for the user's account. */
export const models = { claude: modelsOf(Kind.Claude), codex: modelsOf(Kind.Codex) };
