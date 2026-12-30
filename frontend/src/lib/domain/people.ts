/** How others who are connected are shown: their names, initials, colors, and where they are. */
import type { Someone } from '#lib/domain/types.ts';
import { t, tn } from './i18n/index.ts';

export type { Someone };

/** A person has the name of their device until there are guests, who have names of their own. */
export const nameOf = (p: Someone) => p.person.name || p.device;

/** One or two letters or digits from the words of a name. */
export function initials(name: string) {
	const words = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean);
	const letters = words.slice(0, 2).map((w) => Array.from(w)[0]);
	return (letters.join('') || Array.from(name.trim())[0] || '?').toLocaleUpperCase();
}

/**
 * The colors of people, as classes for the background: of a badge and a cursor, and of a selection. White
 * letters are readable on each of the first ones.
 */
export const BADGE_COLORS = [
	'bg-red-700',
	'bg-orange-700',
	'bg-amber-700',
	'bg-emerald-700',
	'bg-teal-700',
	'bg-blue-700',
	'bg-violet-700',
	'bg-pink-700'
];
export const SELECTION_COLORS = [
	'bg-red-700/30',
	'bg-orange-700/30',
	'bg-amber-700/30',
	'bg-emerald-700/30',
	'bg-teal-700/30',
	'bg-blue-700/30',
	'bg-violet-700/30',
	'bg-pink-700/30'
];

/** How many colors there are for people. */
export const COLORS = BADGE_COLORS.length;

/** The color of a person, which stays the same every time. */
export function colorOf(id: string) {
	let hash = 0x811c9dc5;
	for (let i = 0; i < id.length; i++) hash = Math.imul(hash ^ id.charCodeAt(i), 0x01000193);
	return (hash >>> 0) % COLORS;
}

export const others = (list: readonly Someone[]) => list.filter((p) => !p.you);

/** Who else looks at a terminal or types in it. Those who type come first, so that they are never only counted. */
export const atTerminal = (list: readonly Someone[], id: string) =>
	others(list)
		.filter((p) => p.terminal === id || p.typing === id)
		.sort((a, b) => Number(b.typing === id) - Number(a.typing === id));

/** Who else has a project on display or types in one of its terminals. */
export const inProject = (list: readonly Someone[], project: { id: string; terminals?: readonly { id: string }[] | null }) =>
	others(list).filter((p) => p.project === project.id || project.terminals?.some((terminal) => terminal.id === p.typing));

/** "Rani", "Rani and Budi", or "3 people". */
export const who = (list: readonly Someone[]) => {
	if (list.length > 2) return t('{count} people', { count: list.length });
	return list.length === 2 ? t('{first} and {second}', { first: nameOf(list[0]), second: nameOf(list[1]) }) : list.map(nameOf).join('');
};

/** What is said about those who type in a terminal. Empty if nobody does. */
export function typingText(list: readonly Someone[], terminalId: string) {
	const typing = others(list).filter((p) => p.typing === terminalId);
	return typing.length ? tn(typing.length, '{names} is typing', '{names} are typing', { names: who(typing) }) : '';
}

/** Where a person is, in the words of this window. */
export function whereabouts(
	p: Someone,
	projects: readonly { id: string; name: string; terminals?: readonly { id: string; name: string }[] | null }[]
) {
	for (const project of projects) {
		const typing = project.terminals?.find((terminal) => terminal.id === p.typing);
		if (typing) return t('Typing in {project} · {terminal}', { project: project.name, terminal: typing.name });
	}
	const project = projects.find((q) => q.id === p.project);
	if (!project) return t('Location not shown');
	const terminal = project.terminals?.find((terminal) => terminal.id === p.terminal);
	return terminal ? `${project.name} · ${terminal.name}` : project.name;
}
