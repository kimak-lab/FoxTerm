/** What the page says about projects that members of an organization share with each other. */
import type { GuestConnection, MemberInfo, SessionMode, Share, TeamComputer } from './types.ts';
import { locale, t, tn, type Key } from './i18n/index.ts';

const DAY = 24 * 60 * 60 * 1000;

/** How long something can be shared, in days. */
export const DURATIONS = [1, 7, 30, 90];
export const DEFAULT_DURATION = 30;

export const durationLabel = (days: number) => tn(days, '{count} day', '{count} days');

export const expiry = (days: number, now: number) => new Date(now + days * DAY).toISOString();

/** How long a screen can be shared, in hours. */
export const SCREEN_HOURS = [1, 4, 24, 7 * 24];

export const screenHoursLabel = (hours: number) => (hours < 24 ? tn(hours, '{count} hour', '{count} hours') : durationLabel(hours / 24));

export const expiryHours = (hours: number, now: number) => expiry(hours / 24, now);

/** What the list of who may see the screen says after the name of the organization. */
export function screenShareState(s: { over: boolean; now: boolean; control?: boolean }, until: string) {
	if (s.over) return t('ended {until}', { until });
	if (s.now) return t('can open the screen and use the mouse and keyboard until {until}', { until });
	if (s.control) return t('can only watch while you share, because of a policy, until {until}', { until });
	return t('can watch while you share, until {until}', { until });
}

/** What somebody may do in a project, from the least. Each has all that the one before it has. */
export type ProjectRole = 'viewer' | 'proposer' | 'full';
export const projectRoles: ProjectRole[] = ['viewer', 'proposer', 'full'];

/** Keys, which are translated where they are shown. */
export const projectRoleLabel: Record<ProjectRole, Key> = { viewer: 'Watch|role', proposer: 'Propose', full: 'Full access' };

export const projectRoleText: Record<ProjectRole, Key> = {
	viewer: 'They see the terminals. They cannot type, open files, or see other projects.',
	proposer: 'They also write prompts with you in the shared draft of an AI session. Only you can send them.',
	full: 'They type in the terminals, answer the agents, and open and close terminals. In a shell, that is as much as you can do on this computer yourself.'
};

const isRole = (role: string | undefined): role is ProjectRole => projectRoles.includes(role as ProjectRole);

export const projectRoleName = (role: string | undefined) => (isRole(role) ? t(projectRoleLabel[role]) : (role ?? ''));

/** What a policy lets the user choose. Full access is only for a person. */
export function rolesUnder(policy: { maxRole?: string } | undefined, group: boolean) {
	const max = policy?.maxRole;
	const last = !max ? projectRoles.length - 1 : Math.max(0, projectRoles.indexOf(max as ProjectRole));
	return projectRoles.slice(0, last + 1).filter((r) => r !== 'full' || !group);
}

/** How long a policy lets the user share something, in days. There is always a choice. */
export function durationsUnder(policy: { maxDays?: number } | undefined) {
	const max = policy?.maxDays ?? 0;
	if (!max) return DURATIONS;
	const list = DURATIONS.filter((d) => d <= max);
	return list.at(-1) === max ? list : [...list, max];
}

/** What a dialog starts with for a role: less time for more rights, as far as the policy has it. */
export const defaultDuration = (role: string, durations: readonly number[]) => durations.filter((d) => d <= (role === 'full' ? 7 : DEFAULT_DURATION)).at(-1) ?? durations[0];

/** The rules of an organization in words. Empty without any. */
export function policyText(p: { maxRole?: string; maxDays?: number; confirmAgents?: boolean; noScreens?: boolean; noWikiAgents?: boolean } | undefined) {
	const rules: string[] = [];
	if (p?.maxRole === 'viewer') rules.push(t('others can only watch'));
	else if (p?.maxRole === 'proposer') rules.push(t('others can watch and propose, but not type'));
	else if (p?.maxRole && p.maxRole !== 'full') rules.push(t('others can only watch'));
	if (p?.maxDays) rules.push(t('sharing ends after {duration} at most', { duration: durationLabel(p.maxDays) }));
	if (p?.confirmAgents) rules.push(t('agents ask you before they send a prompt in a shared project'));
	if (p?.noScreens) rules.push(t('nobody can share their screen with others'));
	if (p?.noWikiAgents) rules.push(t('agents cannot use the wiki'));
	return rules.join(', ');
}

/** Whether the typed name is the one of the person. The app checks it too. */
export const sameName = (typed: string, name: string) => {
	const plain = (s: string) => s.trim().split(/\s+/).join(' ').toLowerCase();
	return plain(typed) !== '' && plain(typed) === plain(name);
};

/** The members that a project can be shared with: everybody but the user. */
export const candidates = (list: readonly MemberInfo[] | null | undefined, me: string) => (list ?? []).filter((m) => m.id !== me);

type Who = Pick<Share, 'account' | 'org' | 'member'> & { group?: string };
type Guest = Pick<GuestConnection, 'account' | 'org' | 'member'> & { groups?: readonly string[] | null };

/** Whether somebody has left the organization, or was removed, or whether a group is gone. Without a list, nobody knows. */
export const hasLeft = (
	share: Who,
	org: Pick<Who, 'account' | 'org'> | undefined,
	members: readonly Pick<MemberInfo, 'id'>[] | undefined,
	groups?: readonly { id: string }[]
) =>
	!!org &&
	share.account === org.account &&
	share.org === org.org &&
	(share.group ? !!groups && !groups.some((g) => g.id === share.group) : !!members && !members.some((m) => m.id === share.member));

const can: Record<ProjectRole, Key> = {
	viewer: 'can watch until {until}',
	proposer: 'can watch and propose until {until}',
	full: 'has full access until {until}'
};

/** What the list of shares says after the name of the organization. */
export function shareState(s: { over: boolean; now: string; group?: string }, left: boolean, until: string) {
	if (left) return s.group ? t('this group is not there anymore') : t('not a member anymore');
	if (s.over) return t('ended {until}', { until });
	return t(isRole(s.now) ? can[s.now] : can.viewer, { until });
}

/** Whether a guest is one that a project is shared with: the person, or somebody in the group. */
export const sameGuest = (guest: Guest, share: Who) =>
	guest.account === share.account && guest.org === share.org && (share.group ? !!guest.groups?.includes(share.group) : guest.member === share.member);

/** The terminals of a project that a guest watches now. */
export const watchedBy = (share: Who, guests: readonly GuestConnection[], terminals: readonly { id: string; name: string }[]) =>
	terminals.filter((one) => guests.some((g) => sameGuest(g, share) && g.terminals?.includes(one.id))).map((one) => one.name);

/** The name of a guest without the address, which only the lists need. */
export const shortName = (name: string) => name.replace(/ <[^<>]*>$/, '') || t('A member');

/** Who watches a terminal: "Budi is watching", or "Budi and Rani are watching". Empty for nobody. */
export function watchingText(guests: readonly Pick<GuestConnection, 'name'>[]) {
	const names = [...new Set(guests.map((g) => shortName(g.name)))];
	if (!names.length) return '';
	if (names.length === 1) return t('{name} is watching', { name: names[0] });
	return t('{names} and {last} are watching', { names: names.slice(0, -1).join(', '), last: names[names.length - 1] });
}

/** The permission modes in which an AI CLI changes files or runs commands without asking each time. */
export const looseModes = (modes: readonly SessionMode[] | null | undefined) => (modes ?? []).filter((m) => m.mode !== '' && m.mode !== 'manual' && m.mode !== 'plan');

/** A number of bytes, as the bill of a provider counts them. */
export function traffic(bytes: number) {
	const gb = bytes / 1e9;
	const small = locale() === 'id' ? gb.toFixed(1).replace('.', ',') : gb.toFixed(1);
	return bytes < 1e6 ? t('less than 1 MB') : gb < 1 ? `${Math.round(bytes / 1e6)} MB` : `${gb < 10 ? small : Math.round(gb)} GB`;
}

/** Whose computer it is, as the sidebar names it. */
export const teamName = (c: Pick<TeamComputer, 'person' | 'name'>) => (c.person ? `${c.person} · ${c.name}` : c.name);

/** How a connection goes. Over the internet, it starts at the relay of the server, and leaves it if the routers allow that. */
export function wayLabel(c: { relayed: boolean; direct: boolean }): string {
	if (!c.relayed) return t('Direct');
	return c.direct ? t('Over the internet, without the relay') : t('Over the internet');
}
