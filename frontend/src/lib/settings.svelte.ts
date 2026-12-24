import { Events } from '@wailsio/runtime';
import { SettingsService, type SettingsState } from '../../bindings/ai-cli-interactive';
import type { Settings as Values } from '../../bindings/ai-cli-interactive/internal/settings';

class Settings {
	// Set by load, before the first component is created.
	#state = $state.raw<SettingsState>()!;
	#saving: Promise<unknown> = Promise.resolve();

	current = $derived(this.#state.settings);
	/** Whether the dark theme is shown, also if that is because of the desktop. */
	dark = $derived(this.#state.dark);
	/** The programs used where the settings name none. */
	detected = $derived(this.#state.detected);

	async load() {
		this.#set(await SettingsService.Get());
	}

	/** Follows the desktop's theme. Returns a function that stops it. */
	connect() {
		return Events.On('settings', (e) => this.#set(e.data));
	}

	/** Saves some of the settings. They only change here if the app accepts them. */
	save(change: (current: Values) => Partial<Values>) {
		// Every save sends all settings, so it has to wait for the one before it.
		const saved = this.#saving.then(async () =>
			this.#set(await SettingsService.Save({ ...this.current, ...change(this.current) }))
		);
		this.#saving = saved.catch(() => {});
		return saved;
	}

	#set(state: SettingsState) {
		this.#state = state;
		document.documentElement.classList.toggle('dark', state.dark);
		document.documentElement.classList.toggle('light', !state.dark);
	}
}

export const settings = new Settings();
