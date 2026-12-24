import { RemoteComputersService, SettingsService } from '../../bindings/foxterm';
import { Kind } from '../../bindings/foxterm/internal/session';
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

const modelsOf = (kind: Kind, computerId?: string) =>
	new Catalog(async () =>
		((await (computerId ? RemoteComputersService.Models(computerId, kind) : SettingsService.Models(kind))) ?? []).map((m) => ({
			value: m.id,
			label: m.label || m.id,
			description: m.description
		}))
	);

/** The models that each AI CLI offers for the user's account. */
export const models = { claude: modelsOf(Kind.Claude), codex: modelsOf(Kind.Codex) };

const remoteModels = new Map<string, typeof models>();

/** The models on another computer, or on this one without an ID. */
export function modelsOn(computerId?: string) {
	if (!computerId) return models;
	let found = remoteModels.get(computerId);
	if (!found) remoteModels.set(computerId, (found = { claude: modelsOf(Kind.Claude, computerId), codex: modelsOf(Kind.Codex, computerId) }));
	return found;
}
