/**
 * The rules of the window with the screen of another computer that need no page: reading the messages of
 * the app, and turning the mouse and the keys of the user into the messages for it. The messages are those
 * of internal/adapter/remote/client/screen.go.
 */
import type { Person } from '#lib/domain/types.ts';
import { locale, t, tn } from './i18n/index.ts';

export interface ScreenViewer {
	id: string;
	person: Person;
	device: string;
	you: boolean;
}

/** What the other computer says about its screen, as api.ScreenState. */
export interface ScreenInfo {
	kind: string;
	canControl: boolean;
	/** The ID of the viewer that has control. */
	holder?: string;
	locked?: boolean;
	viewers: ScreenViewer[];
	/** Whether whoever has control can copy and paste between the two computers. Nothing if that is unknown. */
	clipboard?: 'on' | 'off' | 'not-allowed' | 'old' | '';
}

/** Files on their way between the two computers, as clipMoveNews. */
export interface FileMove {
	id: number;
	toHost: boolean;
	count: number;
	size: number;
	done: number;
	/** The user has to agree first. */
	asks: boolean;
}

export interface ScreenNews {
	type: 'state';
	name: string;
	status: 'connecting' | 'on' | 'waiting' | 'stopped';
	code?: string;
	message?: string;
	screen?: ScreenInfo;
}

export interface Pointer {
	id: string;
	x: number;
	y: number;
}

export interface ScreenPicture {
	type: 'picture';
	key: boolean;
	width: number;
	height: number;
	data: Uint8Array;
}

export type ScreenMessage =
	| ScreenNews
	| ScreenPicture
	| { type: 'pointers'; pointers?: Pointer[] }
	| { type: 'delay'; delay: number }
	| { type: 'moves'; moves?: FileMove[] }
	/** Whether this window gets the keys that the desktop usually takes itself. */
	| { type: 'keys'; got?: boolean }
	| { type: 'notice'; message: string };

const PICTURE_HEAD = 6;

/** Reads a binary message of the app. Returns nothing for what is not one. */
export function readScreenMessage(data: Uint8Array): ScreenMessage | undefined {
	if (data[0] === 1 && data.length > PICTURE_HEAD) {
		const view = new DataView(data.buffer, data.byteOffset, PICTURE_HEAD);
		return { type: 'picture', key: data[1] === 1, width: view.getUint16(2), height: view.getUint16(4), data: data.subarray(PICTURE_HEAD) };
	}
	if (data[0] !== 0) return;
	try {
		const message = JSON.parse(new TextDecoder().decode(data.subarray(1)));
		if (['state', 'pointers', 'delay', 'moves', 'keys', 'notice'].includes(message?.type)) return message;
	} catch {
		// Not for this window.
	}
}

/** Something that whoever has control does, as api.ScreenInputOne. */
export interface ScreenInput {
	kind: 'move' | 'button' | 'wheel' | 'key' | 'release';
	x?: number;
	y?: number;
	button?: number;
	key?: string;
	down?: boolean;
}

/**
 * Adds an input to those that wait to be sent. Only the last place of the mouse counts, and turns of the
 * wheel add up, but nothing moves past a key or a button.
 */
export function addInput(list: ScreenInput[], input: ScreenInput) {
	const last = list.at(-1);
	if (last?.kind === 'move' && input.kind === 'move') list[list.length - 1] = input;
	else if (last?.kind === 'wheel' && input.kind === 'wheel') {
		list[list.length - 1] = { kind: 'wheel', x: (last.x ?? 0) + (input.x ?? 0), y: (last.y ?? 0) + (input.y ?? 0) };
	} else list.push(input);
}

/** Where a point of the window is on the screen, from 0 to 1. box is where the screen is drawn. */
export function partOf(at: { clientX: number; clientY: number }, box: { left: number; top: number; width: number; height: number }) {
	const part = (n: number, size: number) => (size > 0 ? Math.min(Math.max(n / size, 0), 1) : 0);
	return { x: part(at.clientX - box.left, box.width), y: part(at.clientY - box.top, box.height) };
}

/** How many pixels a notch of the wheel scrolls. */
const NOTCH = 100;
export const notches = (pixels: number) => pixels / NOTCH;

/** The size of the screen in the window, in CSS pixels. Without fit, a pixel of it is one of the display. */
export function drawnSize(picture: { width: number; height: number }, space: { width: number; height: number }, fit: boolean, ratio: number) {
	if (!picture.width || !picture.height) return { width: 0, height: 0 };
	const scale = fit ? Math.min(space.width / picture.width, space.height / picture.height) : 1 / (ratio || 1);
	return { width: Math.floor(picture.width * scale), height: Math.floor(picture.height * scale) };
}

/** Moves the keyboard from the screen to the buttons of the window: every other key belongs to the screen. */
export const leavesScreen = (e: Pick<KeyboardEvent, 'ctrlKey' | 'altKey' | 'shiftKey' | 'code'>) =>
	e.ctrlKey && e.altKey && e.shiftKey && e.code === 'KeyX';
export const LEAVE_KEYS = 'Ctrl+Alt+Shift+X';

/**
 * The name of a key for the other computer, or nothing if the key stays here. WebKitGTK has older names for the
 * Super key than the host, and gets it also when the desktop acts on it. Without this, it would do something on
 * both computers.
 */
export function remoteKey(code: string, hasKeys: boolean) {
	if (code !== 'OSLeft' && code !== 'OSRight') return code;
	return hasKeys ? code.replace('OS', 'Meta') : '';
}

/** Shortcuts to choose from, for when the desktop of this computer takes them before the window gets them. */
export const SHORTCUTS: { label: string; keys: string[] }[] = [
	{ label: 'Super', keys: ['MetaLeft'] },
	{ label: 'Alt+Tab', keys: ['AltLeft', 'Tab'] },
	{ label: 'Alt+F4', keys: ['AltLeft', 'F4'] },
	{ label: 'Super+L', keys: ['MetaLeft', 'KeyL'] },
	{ label: 'Ctrl+Alt+Delete', keys: ['ControlLeft', 'AltLeft', 'Delete'] },
	{ label: 'Print Screen', keys: ['PrintScreen'] }
];

/** Presses keys one after the other, and lets them go in the other order. */
export const pressAll = (keys: readonly string[]): ScreenInput[] => [
	...keys.map((key) => ({ kind: 'key' as const, key, down: true })),
	...keys.toReversed().map((key) => ({ kind: 'key' as const, key, down: false }))
];

/** Who has control, in words. */
export function controlText(info: ScreenInfo) {
	const holder = info.viewers.find((v) => v.id === info.holder);
	if (!holder) return info.canControl ? t('Nobody has control') : t('View only');
	return holder.you ? t('You have control') : t('{name} has control', { name: holder.person.name || holder.device });
}

/** Why nothing can be copied between the two computers, or nothing if it can. */
export function clipboardProblem(info: ScreenInfo, name: string) {
	switch (info.clipboard) {
		case 'off':
			return t('Copying between the two computers is turned off on {name}, in Settings > Remote access.', { name });
		case 'not-allowed':
			return t('To copy between the two computers, set up the screen again on {name}, in Settings > Remote access, and keep “Allow Clipboard Access” on in the dialog.', { name });
		case 'old':
			return t('To copy between the two computers, update FoxTerm on {name}.', { name });
	}
	return '';
}

export function sizeText(bytes: number) {
	const units = ['KB', 'MB', 'GB', 'TB'];
	let unit = 0;
	while (bytes >= 1000 && unit < units.length) {
		bytes /= 1000;
		unit++;
	}
	if (!unit) return t('{count} bytes', { count: Math.round(bytes) });
	const fraction = locale() === 'id' ? bytes.toFixed(1).replace('.', ',') : bytes.toFixed(1);
	return `${bytes < 10 ? fraction : Math.round(bytes)} ${units[unit - 1]}`;
}

/** What is copied where, in words. */
export function moveText(m: FileMove, name: string) {
	const what = tn(m.count, '{count} file', '{count} files');
	if (m.asks) {
		const args = { what, size: sizeText(m.size), name };
		return m.toHost ? t('Copy {what} ({size}) to {name}?', args) : t('Copy {what} ({size}) from {name}?', args);
	}
	const args = { what, name, done: sizeText(m.done), size: sizeText(m.size) };
	return m.toHost ? t('Copying {what} to {name}: {done} of {size}', args) : t('Copying {what} from {name}: {done} of {size}', args);
}

/** Why the video cannot be shown. Only a decoder that does not exist is a matter of packages. */
export function decoderProblem(error: unknown, supported: boolean) {
	if (!supported) return t('This computer cannot show the video, because its web view is too old. On Linux, FoxTerm needs WebKitGTK 2.44 or newer for this.');
	if (error instanceof Error && error.name === 'NotSupportedError')
		return t('This computer cannot show the video. On Linux, WebKitGTK needs the package gstreamer1.0-plugins-good, and FoxTerm a restart after that.');
	return t('This computer cannot show the video: {error}', { error: error instanceof Error ? error.message || error.name : String(error) });
}

/** Remembers failures of the decoder, and tells when there are too many to go on. */
export function failures(limit = 3, within = 10_000) {
	let times: number[] = [];
	return (now: number) => {
		times = [...times.filter((at) => now - at < within), now];
		return times.length >= limit;
	};
}
