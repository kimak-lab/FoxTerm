import { tm } from './i18n/index.ts';

/** What to show the user about an error. */
export function errorText(e: unknown) {
	return tm(e instanceof Error ? e.message : String(e));
}
