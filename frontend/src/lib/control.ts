/** What is said about control of a terminal, which only matters between different persons. */
import type { Control, Person } from '../../bindings/foxterm/internal/remote/api';

export type { Control };

/** What the app sends once with "control-news", see api.News. No service returns it, so it has no binding. */
export interface News {
	terminal: string;
	kind: string;
	by?: Person;
}

/** Only the owner of the computer that runs the terminal has no name. */
export const personName = (p: Person | undefined) => p?.name || 'The owner';

/** What is shown with a terminal that someone has control of. */
export function controlText(c: Control) {
	if (c.request) return `${personName(c.asker)} asks for control.`;
	if (c.yours) return 'You have control.';
	return `${personName(c.holder)} has control.${c.asked ? ' You have asked for it.' : ''}`;
}

/** What the user can do about it. */
export function controlChoice(c: Control): 'answer' | 'take' | 'ask' | undefined {
	if (c.request) return 'answer';
	if (c.yours || (c.asked && !c.mayTake)) return undefined;
	return c.mayTake ? 'take' : 'ask';
}

/** What has just happened to the user. Empty for a kind of a newer version. */
export function newsText(n: News) {
	switch (n.kind) {
		case 'taken':
			return `${personName(n.by)} took control.`;
		case 'given':
			return `${personName(n.by)} gave you control.`;
		case 'kept':
			return `${personName(n.by)} keeps control.`;
		case 'free':
			return `${personName(n.by)} no longer has control. You can type.`;
		case 'send-asked':
			return `${personName(n.by)} asks you to send the shared draft.`;
		default:
			return '';
	}
}
