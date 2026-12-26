import type { OwnProfile } from './types.ts';

// The profiles that the user has in Chrome or Brave itself, next to those of FoxTerm.

/** Tells such a profile from the others in a list. The ID of a profile of FoxTerm has only hexadecimal digits. */
export const keyOf = (p: OwnProfile) => `own:${JSON.stringify([p.path, p.directory])}`;

export const fromKey = (list: OwnProfile[], key: string) => list.find((p) => keyOf(p) === key);

/** Names can be the same, so the account is there too, or the name of the folder. */
export const title = (p: OwnProfile) => `${p.name} (${p.account || p.directory})`;

/** The profiles of each browser, in the order of the list. */
export function groups(list: OwnProfile[]) {
	const all: { browser: string; profiles: OwnProfile[] }[] = [];
	for (const p of list) {
		const group = all.find((g) => g.browser === p.browser);
		if (group) group.profiles.push(p);
		else all.push({ browser: p.browser, profiles: [p] });
	}
	return all;
}
