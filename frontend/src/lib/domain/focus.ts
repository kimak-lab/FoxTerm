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

/** The organization that the user has chosen. Undefined for all of them, and if there is nothing to choose anymore. */
export function focusOf<M extends Place>(memberships: readonly M[], chosen: string): M | undefined {
	return memberships.length > 1 ? memberships.find((m) => keyOf(m) === chosen) : undefined;
}

/** The organization of a project of this computer. One that the user has left counts as none, or the project could not be found. */
export function homeOf<M extends Place>(projectId: string, homes: readonly Home[], memberships: readonly M[]): M | undefined {
	const home = homes.find((h) => h.project === projectId);
	return home && memberships.find((m) => keyOf(m) === keyOf(home));
}

/** Whether something of an organization is shown. What belongs to none always is. */
export const shownIn = (focus: Place | undefined, home: Place | undefined) => !focus || !home || keyOf(focus) === keyOf(home);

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
