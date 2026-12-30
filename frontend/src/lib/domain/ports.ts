/** What the window shows about the ports of another computer that the user can open on this one. */
import { t, type Key } from './i18n/index.ts';

/** A port in the list of a project. local is the number here that the user has chosen, or 0. */
export interface SavedPort {
	remote: number;
	local?: number;
}

/** A port that is on, or that was turned off for a reason, as in State.Ports. */
export interface PortState {
	remote: number;
	/** The number here, 0 while the port is not open here. */
	local: number;
	status: string;
	/** Why local differs from remote. */
	moved: string;
	/** Browsers refuse to open local. */
	blocked: boolean;
	message: string;
}

/** The address of a port that is open here. rest is the path, the query, and the fragment. */
export const portURL = (local: number, rest = '/') => `http://localhost:${local}${rest}`;

/** Whether the user has turned a port on. One that is off is not in State.Ports, or says why it is off. */
export const turnedOn = (state?: PortState) => !!state && state.status !== 'off';

/** The port number in what the user has typed, or undefined. */
export function parsePort(text: string) {
	const digits = text.trim();
	const number = Number(digits);
	return /^\d+$/.test(digits) && number >= 1 && number <= 65535 ? number : undefined;
}

const labels: Record<string, Key> = { connecting: 'Connecting…', on: 'On|port', waiting: 'Disconnected', off: 'Off|port' };

function movedNote(moved: string, remote: number, local: number) {
	const reasons: Record<string, Key> = {
		chosen: 'You chose {local} for port {remote}.',
		'in-use': '{remote} is in use on this computer, so it is {local} here.',
		rights: 'Port {remote} needs administrator rights on this computer, so it is {local} here.',
		reserved: 'Port {remote} is reserved on this computer, so it is {local} here.',
		blocked: 'Your browser blocks port {remote}, so it is {local} here.'
	};
	const reason = reasons[moved];
	return reason && `${t(reason, { local, remote })} ${t('Sign-in redirects, CORS rules, and addresses that name port {remote} may not work.', { remote })}`;
}

/** One line of the list of ports. online is whether there is a connection to the other computer. */
export function portRow(port: SavedPort, state: PortState | undefined, online: boolean) {
	const on = turnedOn(state);
	// A port that is off gets this number when it is turned on, unless it is taken then.
	const local = state?.local || port.local || (on ? 0 : port.remote);
	const moved = state?.local ? state.moved : local && local !== port.remote ? 'chosen' : '';
	const notes = [movedNote(moved, port.remote, local)];
	if (state?.blocked) notes.push(t('Your browser blocks port {local}. Choose another number for this computer to open it.', { local }));
	return {
		on,
		here: local ? `localhost:${local}` : '—',
		status: online ? (labels[state?.status ?? 'off'] ? t(labels[state?.status ?? 'off']) : '') : t('Disconnected'),
		canOpen: online && state?.status === 'on' && !state.blocked,
		/** A port cannot be turned on without a connection, but it can be turned off. */
		canToggle: on || online,
		notes: notes.filter((n) => !!n),
		message: state?.message ?? ''
	};
}
