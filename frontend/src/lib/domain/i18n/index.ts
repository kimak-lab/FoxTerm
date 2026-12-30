/**
 * The language of the page. English is the key of every text, so that the code reads as it did before, and a text
 * that has no translation does not pass the type check. See CONTRIBUTING.md.
 */
import { id } from './id/index.ts';
import { translate } from './messages.ts';
import messages from './messages.id.json' with { type: 'json' };

export type Locale = 'en' | 'id';

/** A text that the page can show: its English wording. */
export type Key = keyof typeof id;

type Args = Record<string, string | number>;

let source: () => Locale = () => 'en';

/** Where the language comes from. It is asked again for every text, so that the page follows a change. */
export function useLocale(from: () => Locale) {
	source = from;
}

export const locale = () => source();

/** Puts args in the places such as {name}. A place without an argument stays, to put markup there. */
const fill = (text: string, args: Args) => text.replace(/\{(\w+)\}/g, (place, name) => (name in args ? String(args[name]) : place));

/** The text in the language of the page. */
export function t(key: Key, args: Args = {}): string {
	// What follows a "|" only tells two translations of the same English word apart.
	return fill(source() === 'id' ? id[key] : key.replace(/\|\w+$/, ''), args);
}

/** The text for a number of things, which {count} stands for. */
export const tn = (count: number, one: Key, other: Key, args: Args = {}) => t(count === 1 ? one : other, { count, ...args });

/** A message of the app or of another computer, such as an error, in the language of the page as far as it is known. */
export const tm = (message: string) => (source() === 'id' ? translate(message, messages) : message);

/** What dates are written for. In English, this is the format of the system, if that is English too. */
function dateLocale() {
	if (source() === 'id') return 'id-ID';
	return navigator.language?.startsWith('en') ? undefined : 'en';
}

export const formatDate = (at: string | number, options: Intl.DateTimeFormatOptions = { dateStyle: 'medium' }) =>
	new Date(at).toLocaleDateString(dateLocale(), options);

export const formatTime = (at: string | number, options: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit' }) =>
	new Date(at).toLocaleTimeString(dateLocale(), options);

export const formatDateTime = (at: string | number, options: Intl.DateTimeFormatOptions = { dateStyle: 'medium', timeStyle: 'short' }) =>
	new Date(at).toLocaleString(dateLocale(), options);

export const formatNumber = (n: number) => n.toLocaleString(source() === 'id' ? 'id-ID' : 'en');
