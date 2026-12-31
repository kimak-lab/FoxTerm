import type { Directory, LogEntry, MemberInfo, OrganizationDetails, ServerInfo } from './types.ts';
import { t, tn, type Key } from './i18n/index.ts';

/** What the server lets the user do. It decides itself; this only keeps the page from offering what it refuses. */
export type Role = 'owner' | 'admin' | 'member';

/** Keys, which are translated where they are shown. */
export const roleLabel: Record<Role, Key> = { owner: 'Owner', admin: 'Admin', member: 'Member' };

export const roleText: Record<Role, Key> = {
	owner: 'Manages everybody and the organization itself.',
	admin: 'Invites and removes members.',
	member: 'Sees what others share with them.'
};

const known = (role: string | undefined): role is Role => role === 'owner' || role === 'admin' || role === 'member';

export const labelOf = (role: string | undefined) => (known(role) ? t(roleLabel[role]) : (role ?? ''));

/** Which roles somebody with this role can give in an invitation. */
export function invites(mine: string | undefined): Role[] {
	if (mine === 'owner') return ['member', 'admin', 'owner'];
	return mine === 'admin' ? ['member'] : [];
}

export const mayChangeRole = (mine: string | undefined) => mine === 'owner';

export const mayRemove = (mine: string | undefined, member: Pick<MemberInfo, 'role'>) =>
	mine === 'owner' || (mine === 'admin' && (member.role as string) === 'member');

/** The only Owner cannot leave or become something else. */
export const isLastOwner = (o: Pick<OrganizationDetails, 'list'>, member: Pick<MemberInfo, 'role'>) =>
	(member.role as string) === 'owner' && (o.list ?? []).filter((m) => (m.role as string) === 'owner').length === 1;

/** Owners and Admins make groups, and set the policy. */
export const mayManage = (mine: string | undefined) => mine === 'owner' || mine === 'admin';

/** Events of the log in words. What a newer server has is shown as it is called there. */
const events: Record<string, Key> = {
	'guest-connect': 'connected to a computer',
	'guest-disconnect': 'disconnected from a computer',
	'guest-approve': 'asked to be let in on a computer',
	'guest-watch': 'started to watch a terminal',
	'guest-unwatch': 'stopped watching a terminal',
	'screen-watch': 'started to watch the screen of a computer',
	'screen-leave': 'stopped watching the screen of a computer',
	'screen-control': 'got or gave up control of a screen',
	'draft-ask': 'asked to send a shared draft',
	'draft-send': 'sent a shared draft',
	'control-take': 'started to type in a terminal',
	'control-give': 'got control of a terminal',
	'control-take-over': 'took control of a terminal',
	start: 'opened a new terminal',
	open: 'opened a terminal again',
	remove: 'closed a terminal',
	confirm: 'answered an agent',
	'organization-create': 'made the organization',
	'key-change': 'changed the key of the organization',
	'policy-change': 'changed the policy',
	'member-join': 'joined',
	'member-role': 'changed the role of a member',
	'member-remove': 'removed a member',
	'member-leave': 'left',
	'invitation-create': 'invited somebody',
	'invitation-cancel': 'cancelled an invitation',
	'invitation-refuse': 'refused somebody who had an invitation',
	'invitation-approve': 'let somebody in who had an invitation',
	'device-add': 'added a device',
	'device-revoke': 'removed a device',
	'group-create': 'made a group',
	'group-rename': 'renamed a group',
	'group-change': 'changed who is in a group',
	'group-delete': 'deleted a group',
	'directory-on': 'connected the directory of the company',
	'directory-token': 'made a new token for the directory',
	'directory-off': 'disconnected the directory of the company',
	'directory-user-add': 'let somebody join',
	'directory-user-address': 'changed the address of somebody who may join',
	'directory-user-end': 'does not let somebody join anymore',
	'directory-user-connect': 'manages a member from now on',
	'directory-refuse': 'has tried to remove an Owner',
	'wiki-delete-forever': 'deleted a page of the wiki for good',
	'wiki-delete-revision': 'deleted an old version of a page for good',
	'wiki-export': 'exported the wiki',
	'wiki-import': 'added files to the wiki',
	'restore-review': 'checked the members after a restore',
	'restore-confirm': 'confirmed the Owners after a restore'
};

export const eventText = (e: Pick<LogEntry, 'event'>) => (events[e.event] ? t(events[e.event]) : e.event.replaceAll('-', ' '));

/** What a directory does here, in one paragraph. */
export function directoryText(d: Directory, date: (at: string) => string): string {
	const people = tn(d.users ?? 0, '{count} person', '{count} people');
	const groups = tn(d.groups ?? 0, '{count} group', '{count} groups');
	const connected = d.maker ? t('Connected by {name}.', { name: d.maker }) : t('Connected.');
	const has = t('It has {people} ({joined} joined) and {groups}.', { people, joined: d.joined ?? 0, groups });
	const called = d.called ? t('It has called last on {date}.', { date: date(d.called as string) }) : t('It has not called yet.');
	return `${connected} ${has} ${called}`;
}

const WEEK = 7 * 24 * 60 * 60 * 1000;

/** Whether a member has added a device lately, after they joined. */
export function newDevice(m: Pick<MemberInfo, 'joined' | 'newestDevice'>, now: number) {
	if (!m.newestDevice) return false;
	const added = Date.parse(m.newestDevice);
	return now - added < WEEK && added > Date.parse(m.joined);
}

/** The page with the code of a server, or nothing if its address is not one of a web page. */
export function sourceOf(s: Pick<ServerInfo, 'source'>) {
	return /^https?:\/\//i.test(s.source) ? s.source : '';
}

const systems: Record<string, string> = { linux: 'Linux', darwin: 'macOS', windows: 'Windows' };

/** The system of a device, which the server has as Go calls it. */
export const systemLabel = (system: string) => systems[system] ?? system;

/** A server without its scheme, the way that people write it. */
export const hostOf = (address: string) => address.replace(/^https:\/\//, '');
