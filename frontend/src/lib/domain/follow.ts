/**
 * The rules of following the view of someone else: what the window shows meanwhile, and what ends it. Following
 * only changes what this window shows: it never types, and it sends no size.
 */
import { who, type Someone } from '#lib/domain/people.ts';
import { t, tn } from './i18n/index.ts';

/** How long after the last key the user still counts as typing, as long as others see it. */
export const TYPING_MS = 2000;

/** Following does not start while the user types, because it would take the view from under their hands. */
export const mayStart = (typed: number | undefined, now: number) => typed === undefined || now - typed >= TYPING_MS;

/** Keys that are pressed to get somewhere, and not to type or to scroll. */
const PASSING = new Set(['Tab', 'Shift', 'Control', 'Alt', 'AltGraph', 'Meta', 'OS', 'Super', 'Hyper', 'Fn', 'CapsLock', 'NumLock', 'ScrollLock']);

/** Whether a key ends following: everything that types or scrolls, and Escape. */
export const stopsFollowing = (key: string) => !PASSING.has(key);

/** How many lines a terminal is scrolled up from its bottom. */
export const linesUp = (baseY: number, viewportY: number) => Math.max(0, baseY - viewportY);

/**
 * The line to put at the top, to be as far up as the followed one. It is counted from the bottom, because the two
 * do not keep the same history. Without that line, it is the oldest one there is.
 */
export const scrollLine = (baseY: number, lines: number) => Math.max(0, baseY - Math.max(0, lines));

/**
 * Where the followed one is, as far as this window can show it. Undefined if it cannot: they may be in a project
 * that is not shared with the user, hide where they are, or be on another computer. Which of these it is stays
 * unknown.
 */
export function viewOf<T extends { id: string }, P extends { id: string; terminals?: readonly T[] | null }>(
	person: Someone,
	projects: readonly P[]
) {
	const project = projects.find((p) => p.id === person.project);
	return project && { project, terminal: project.terminals?.find((t) => t.id === person.terminal) };
}

/** What the window says while it follows. */
export const followingText = (name: string, seen: boolean) => (seen ? t('Following {name}', { name }) : t('{name} is somewhere you cannot see', { name }));

/** Why following has ended by itself. person is what is known of the followed one now. */
export const endedText = (name: string, person: Someone | undefined) =>
	person
		? t('Stopped following {name}: the two views would follow each other.', { name })
		: t('Stopped following {name}: they are no longer connected.', { name });

/** "Rani follows you", "Rani and Budi follow you", or "" if nobody does. */
export function followersText(list: readonly Someone[]) {
	if (!list.length) return '';
	return tn(list.length, '{names} follows you', '{names} follow you', { names: who(list) });
}
