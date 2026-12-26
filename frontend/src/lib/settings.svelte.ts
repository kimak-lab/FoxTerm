import { Events } from '@wailsio/runtime';
import { SettingsService, type SettingsState } from '../../bindings/foxterm';
import type { Settings as Values } from '../../bindings/foxterm/internal/settings';

class Settings {
	// Set by load, before the first component is created.
	#state = $state.raw<SettingsState>()!;
	#saving: Promise<unknown> = Promise.resolve();

	current = $derived(this.#state.settings);
	/** Whether the dark theme is shown, also if that is because of the desktop. */
	dark = $derived(this.#state.dark);
	/** The programs used where the settings name none. */
	detected = $derived(this.#state.detected);
	/** The browsers on this computer, also those that cannot be used. */
	browsers = $derived(this.#state.browsers ?? []);

	async load() {
		this.#set(await SettingsService.Get());
	}

	/** Asks again, for what can change outside of the app, such as the installed browsers. */
	reload() {
		// Not while a save is on its way, or the answer could be older than what it saves.
		const loaded = this.#saving.then(() => this.load());
		this.#saving = loaded.catch(() => {});
		return loaded;
	}

	/** Follows the desktop's theme. Returns a function that stops it. */
	connect() {
		return Events.On('settings', (e) => this.#set(e.data));
	}

	/** Whether a project gives no notifications on this computer. */
	muted(projectId: string) {
		return !!this.current.notifications.muted?.some((m) => m.id === projectId);
	}

	/** Turns the notifications of a project off or on again. Its name is shown while its computer is away. */
	mute({ id, name }: { id: string; name: string }, on: boolean) {
		return this.save((s) => {
			const others = (s.notifications.muted ?? []).filter((m) => m.id !== id);
			return { notifications: { ...s.notifications, muted: on ? [...others, { id, name }] : others } };
		});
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
