import { lock } from '#lib/state/lock.svelte.ts';
import { settings } from '#lib/state/settings.svelte.ts';

export const ssr = false;

/** These are loaded before anything is shown, so that neither the wrong theme nor a locked terminal flashes. */
export const load = async () => {
	await Promise.all([settings.load(), lock.load()]);
};
