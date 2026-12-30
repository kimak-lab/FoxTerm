/** Which projects the window shows while the user looks at one organization. It hides them, and stops nothing. */
import { hostOf } from './organizations.ts';
import type { Home, Membership } from './types.ts';

/** An organization as one account knows it. */
export type Place = Pick<Membership, 'account' | 'org'>;

/** An organization as one text, for a list to choose from. Empty for none. */
export const keyOf = (p: Place | undefined) => (p ? `${p.account} ${p.org}` : '');

type Named = Pick<Membership, 'account' | 'org' | 'name' | 'address'>;

/** The names of organizations. Two on different servers can have the same one. */
export function labelOf(m: Named, all: readonly Named[]) {
	return all.some((o) => o.name === m.name && keyOf(o) !== keyOf(m)) ? `${m.name} · ${hostOf(m.address)}` : m.name;
}

/** The organization that the window shows: the chosen one, or else the first. Undefined if there is nothing to choose. */
export function focusOf<M extends Place>(memberships: readonly M[], chosen: string): M | undefined {
	return memberships.length > 1 ? (memberships.find((m) => keyOf(m) === chosen) ?? memberships[0]) : undefined;
}

/**
 * The organization of a project of this computer. One without any belongs to the first, and so does one of an organization
 * that the user has left, or the project could not be found.
 */
export function homeOf<M extends Place>(projectId: string, homes: readonly Home[], memberships: readonly M[]): M | undefined {
	const home = homes.find((h) => h.project === projectId);
	return (home && memberships.find((m) => keyOf(m) === keyOf(home))) ?? memberships[0];
}

/** Whether something of an organization is shown. What belongs to none, like the user's own other computers, always is. */
export const shownIn = (focus: Place | undefined, home: Place | undefined) => !focus || !home || keyOf(focus) === keyOf(home);

/** The projects that do not belong to an organization yet, and so can move there. */
export const outsideOf = <P extends { id: string }>(projects: readonly P[], to: Place | undefined, home: (id: string) => Place | undefined) =>
	projects.filter((p) => keyOf(home(p.id)) !== keyOf(to));

/** How many terminals need the user, by organization. */
export function waitingBy<P extends { id: string }>(projects: readonly P[], home: (id: string) => Place | undefined, waiting: (p: P) => number) {
	const out = new Map<string, number>();
	for (const p of projects) {
		const key = keyOf(home(p.id));
		const count = waiting(p);
		if (key && count) out.set(key, (out.get(key) ?? 0) + count);
	}
	return out;
}
