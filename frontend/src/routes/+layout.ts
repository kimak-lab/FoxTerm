import { settings } from '#lib/state/settings.svelte.ts';

export const ssr = false;

/** The settings are loaded before anything is shown, so that the wrong theme never flashes. */
export const load = () => settings.load();
