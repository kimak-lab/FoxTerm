import { hostOf } from './organizations.ts';
import { t, tn } from './i18n/index.ts';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;


/** How long FoxTerm still works without an answer of a server. Never more than there is. */
export function timeLeft(until: string, now: number): string {
	const left = Date.parse(until) - now;
	if (left >= 2 * DAY) return tn(Math.floor(left / DAY), '{count} day', '{count} days');
	if (left >= 2 * HOUR) return tn(Math.floor(left / HOUR), '{count} hour', '{count} hours');
	return tn(Math.max(1, Math.floor(left / MINUTE)), '{count} minute', '{count} minutes');
}

/** What to add to a question before the user leaves an organization, or all of an account. Empty if they are in another one. */
export function lockWarning(
	accounts: { id: string; signedOut: boolean }[],
	memberships: { account: string; org: string }[],
	leaving: { account: string; org?: string }
): string {
	const others = memberships.filter(
		(m) => (m.account !== leaving.account || (leaving.org !== undefined && m.org !== leaving.org)) && accounts.some((a) => a.id === m.account && !a.signedOut)
	);
	// The space separates it from the question that it is added to.
	return others.length ? '' : ` ${t('FoxTerm locks then, because you are in no other organization. Programs in your terminals keep running.')}`;
}

/** Who does not answer, at the start of a sentence. */
export function silentText(accounts: { address: string; signedOut: boolean }[]): string {
	const servers = accounts.filter((a) => !a.signedOut);
	return servers.length === 1 ? t('{server} does not answer', { server: hostOf(servers[0].address) }) : t('Your servers do not answer');
}
