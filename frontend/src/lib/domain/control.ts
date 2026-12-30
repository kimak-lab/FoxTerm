/** What is said about control of a terminal, which only matters between different persons. */
import type { Control, Person } from '#lib/domain/types.ts';
import { t } from './i18n/index.ts';

export type { Control };

/** What the app sends once with "control-news", see api.News. No service returns it, so it has no binding. */
export interface News {
	terminal: string;
	kind: string;
	by?: Person;
}

/** Only the owner of the computer that runs the terminal has no name. */
export const personName = (p: Person | undefined) => p?.name || t('The owner');

/** What is shown with a terminal that someone has control of. */
export function controlText(c: Control) {
	if (c.request) return t('{name} asks for control.', { name: personName(c.asker) });
	if (c.yours) return t('You have control.');
	const name = personName(c.holder);
	return c.asked ? t('{name} has control. You have asked for it.', { name }) : t('{name} has control.', { name });
}

/** What the user can do about it. */
export function controlChoice(c: Control): 'answer' | 'take' | 'ask' | undefined {
	if (c.request) return 'answer';
	if (c.yours || (c.asked && !c.mayTake)) return undefined;
	return c.mayTake ? 'take' : 'ask';
}

/** What has just happened to the user. Empty for a kind of a newer version. */
export function newsText(n: News) {
	const name = personName(n.by);
	switch (n.kind) {
		case 'taken':
			return t('{name} took control.', { name });
		case 'given':
			return t('{name} gave you control.', { name });
		case 'kept':
			return t('{name} keeps control.', { name });
		case 'free':
			return t('{name} no longer has control. You can type.', { name });
		case 'send-asked':
			return t('{name} asks you to send the shared draft.', { name });
		default:
			return '';
	}
}
