/** Issues on a board: what is shown, where a card goes, and the words for it. It decides nothing that the server does. */
import type { Key } from './i18n/index.ts';
import { formatDate, t } from './i18n/index.ts';
import type { Board, BoardColumn, Card, IssueEvent, MemberInfo, MoveIssues } from './types.ts';

export type Kind = 'epic' | 'story' | 'task' | 'bug';
export type Priority = 'urgent' | 'high' | 'medium' | 'low';
export type ColumnKind = 'todo' | 'doing' | 'done';

/** As in protocol/api/board.go. */
export const MAX_TITLE = 200;
export const MAX_ISSUE_BODY = 32 << 10;
export const MAX_COMMENT = 16 << 10;
export const MAX_NAME = 40;
export const MAX_COLUMNS = 10;
export const MAX_ISSUE_LABELS = 10;
export const MAX_MOVE = 100;
export const POINTS = [0, 1, 2, 3, 5, 8, 13, 21];

/** Keys, which are translated where they are shown. */
export const kindLabel: Record<Kind, Key> = { epic: 'Epic', story: 'Story', task: 'Task', bug: 'Bug' };
export const priorityLabel: Record<Priority, Key> = { urgent: 'Urgent', high: 'High|priority', medium: 'Medium|priority', low: 'Low|priority' };
export const columnLabel: Record<ColumnKind, Key> = { todo: 'To do', doing: 'In progress', done: 'Done|column' };

/** What a newer server has is shown as it is called there. */
export const kindOf = (kind: string | undefined) => (kind && kind in kindLabel ? t(kindLabel[kind as Kind]) : (kind ?? ''));
export const priorityOf = (p: string | undefined) => (p && p in priorityLabel ? t(priorityLabel[p as Priority]) : (p ?? ''));

/** What a new board has. The team can change all of it, so the names are the same for everybody. */
export const firstColumns = (): BoardColumn[] => [
	{ id: '', name: 'To do', kind: 'todo' },
	{ id: '', name: 'In progress', kind: 'doing' },
	{ id: '', name: 'Review', kind: 'doing' },
	{ id: '', name: 'Done', kind: 'done' }
];

/** The colors of labels, as classes for a dot next to the name. */
export const LABEL_COLORS: Record<string, string> = {
	gray: 'bg-zinc-500',
	red: 'bg-red-500',
	orange: 'bg-orange-500',
	amber: 'bg-amber-500',
	green: 'bg-green-500',
	teal: 'bg-teal-500',
	blue: 'bg-blue-500',
	violet: 'bg-violet-500',
	pink: 'bg-pink-500'
};

/** Keys for those who do not see the color. */
export const colorLabel: Record<string, Key> = { gray: 'Gray', red: 'Red', orange: 'Orange', amber: 'Amber', green: 'Green', teal: 'Teal', blue: 'Blue', violet: 'Violet', pink: 'Pink' };

/** The color that the fewest labels have. */
export function nextColor(labels: readonly { color: string }[]) {
	const used = (color: string) => labels.filter((l) => l.color === color).length;
	return Object.keys(LABEL_COLORS).reduce((best, color) => (used(color) < used(best) ? color : best));
}

/** A key for a board with this name: the first letters of its words, or of its only word. */
export function keyFor(name: string, taken: readonly string[] = []) {
	const words = name
		.normalize('NFD')
		.toUpperCase()
		.split(/[^A-Z\u0300-\u036f]+/)
		.map((w) => w.replace(/[^A-Z]/g, ''))
		.filter(Boolean);
	const whole = words.join('');
	const ideas = [words.length > 1 ? words.map((w) => w[0]).join('').slice(0, 6) : whole.slice(0, 4), whole.slice(0, 3), whole.slice(0, 5), whole.slice(0, 6)];
	return ideas.find((key) => validKey(key) && !taken.includes(key)) ?? '';
}

export const validKey = (key: string) => /^[A-Z]{2,6}$/.test(key);

/** Such as SHOP-12. */
export const issueKey = (board: Pick<Board, 'key'> | undefined, card: { number?: number }) => `${board?.key ?? ''}-${card.number ?? ''}`;

/** What is shown. "" stands for nobody, and for no epic. Within one part any may match, and all parts have to. */
export interface Filter {
	people: string[];
	epics: string[];
	kinds: string[];
	labels: string[];
}

export const noFilter = (): Filter => ({ people: [], epics: [], kinds: [], labels: [] });

export const filters = (f: Filter) => f.people.length + f.epics.length + f.kinds.length + f.labels.length > 0;

export function matches(c: Card, f: Filter) {
	const any = (list: string[], value: string) => !list.length || list.includes(value);
	return any(f.people, c.assignee) && any(f.epics, c.epic) && any(f.kinds, c.kind) && (!f.labels.length || !!c.labels?.some((l) => f.labels.includes(l)));
}

/** Where cards go: into a column, or "" to stay in theirs, and before or after another one. */
export interface Move {
	ids: string[];
	to: string;
	before?: string;
	after?: string;
}

/** What the server will make of a move, to show it at once. */
export function moved(cards: readonly Card[], m: Move, columns: readonly BoardColumn[]): Card[] {
	const done = new Set(columns.filter((c) => c.kind === 'done').map((c) => c.id));
	const going = m.ids.flatMap((id) => cards.find((c) => c.id === id) ?? []).map((c) => (m.to && c.kind !== 'epic' ? { ...c, column: m.to, done: done.has(m.to) } : c));
	const next = m.before || m.after;
	if (!next || m.ids.includes(next) || !cards.some((c) => c.id === next)) return cards.map((c) => going.find((g) => g.id === c.id) ?? c);
	const rest = cards.filter((c) => !m.ids.includes(c.id));
	const at = rest.findIndex((c) => c.id === next) + (m.before ? 0 : 1);
	return [...rest.slice(0, at), ...going, ...rest.slice(at)];
}

/** The request for a move. Each says where it was, so that a card that somebody else has moved stays there. */
export const moveRequest = (cards: readonly Card[], m: Move): MoveIssues => ({
	issues: m.ids.map((id) => ({ id, from: cards.find((c) => c.id === id)?.column ?? '' })),
	to: m.to,
	before: m.before ?? '',
	after: m.before ? '' : (m.after ?? '')
});

/**
 * Where a card goes that is dropped in a list: before one of it, or at its end. Undefined if it would stay where it is. The
 * list can leave out some cards, because of a filter.
 */
export function dropped(list: readonly Card[], ids: string[], to: string, before: string | undefined): Move | undefined {
	const rest = list.filter((c) => !ids.includes(c.id));
	const at = before ? rest.findIndex((c) => c.id === before) : -1;
	const target = before && at < 0 ? follower(list, ids, before) : before;
	const move: Move = { ids, to };
	if (target) move.before = target;
	else if (rest.length) move.after = rest.at(-1)!.id;
	const [first] = ids;
	const from = list.findIndex((c) => c.id === first);
	// One card that lands in its own place.
	if (ids.length === 1 && from >= 0 && (list[from + 1]?.id ?? undefined) === target) return;
	return move;
}

/** The first card at or after one that does not move itself. */
function follower(list: readonly Card[], ids: string[], id: string) {
	const at = list.findIndex((c) => c.id === id);
	return at < 0 ? undefined : list.slice(at).find((c) => !ids.includes(c.id))?.id;
}

/** One step up or down in a list, or to its top or bottom. Undefined if it is there already. */
export function step(list: readonly Card[], id: string, where: 'up' | 'down' | 'top' | 'bottom'): Move | undefined {
	const at = list.findIndex((c) => c.id === id);
	if (at < 0) return;
	const move: Move = { ids: [id], to: '' };
	if (where === 'up' || where === 'top') {
		if (!at) return;
		return { ...move, before: list[where === 'up' ? at - 1 : 0].id };
	}
	if (at === list.length - 1) return;
	return { ...move, after: list[where === 'down' ? at + 1 : list.length - 1].id };
}

/** Somebody who can have an issue. */
export interface Member {
	id: string;
	name: string;
	/** They have left the organization, and still have issues. */
	left?: boolean;
}

/** The members, and behind them who has left and still has an issue. Without known members, nobody is said to have left. */
export function membersOf(list: readonly MemberInfo[] | undefined, cards: readonly Card[]): Member[] {
	const out = (list ?? []).filter((m) => m.person).map((m): Member => ({ id: m.person!, name: m.name || m.email }));
	const known = out.length > 0;
	const seen = new Set(out.map((m) => m.id));
	for (const c of cards) {
		if (!c.assignee || seen.has(c.assignee)) continue;
		seen.add(c.assignee);
		out.push({ id: c.assignee, name: c.assigneeName, left: known });
	}
	return out;
}

export const memberName = (m: Pick<Member, 'name' | 'left'>) => (m.left ? t('{name} (left)', { name: m.name }) : m.name);

/** What somebody has done, without their name, which is shown with it. */
export function eventText(e: Pick<IssueEvent, 'part' | 'old' | 'new'>): string {
	const [old, now] = [e.old ?? '', e.new ?? ''];
	switch (e.part) {
		case 'created':
			return t('created the issue');
		case 'text':
			return t('edited the text');
		case 'column':
			return t('moved it from {old} to {new}', { old, new: now });
		case 'assignee':
			return now ? t('assigned it to {name}', { name: now }) : t('unassigned {name}', { name: old });
		case 'priority':
			return t('set the priority to {value}', { value: priorityOf(now) });
		case 'kind':
			return t('set the type to {value}', { value: kindOf(now) });
		case 'points':
			return now ? t('set the points to {value}', { value: now }) : t('removed the points');
		case 'epic':
			return now ? t('added it to the epic {name}', { name: now }) : t('removed it from the epic {name}', { name: old });
		case 'due':
			return now ? t('set the due date to {value}', { value: formatDate(dayTime(now)) }) : t('removed the due date');
		case 'label':
			return now ? t('added the label {name}', { name: now }) : t('removed the label {name}', { name: old });
		case 'deleted':
			return t('deleted the issue');
		case 'restored':
			return t('restored the issue');
	}
	return e.part;
}

/** Whether a day such as 2027-01-31 is over, where the user is. */
export function overdue(due: string, now = new Date()) {
	const today = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;
	return !!due && due < today;
}

/** A day as a time in the middle of it, so that it is the same day everywhere. */
export const dayTime = (due: string) => `${due}T12:00:00`;

const imageLink = /!\[((?:\\.|[^\]\\])*)\]\(image:([A-Z2-7]{26})\)/g;

/** The images that a text has, each once. */
export function imagesIn(text: string) {
	const out = new Map<string, string>();
	for (const [, name, id] of text.matchAll(imageLink)) if (!out.has(id)) out.set(id, name.replace(/\\(.)/g, '$1'));
	return [...out].map(([id, name]) => ({ id, name }));
}

/** The ID of an image in an address of a text. */
export const imageOf = (address: string) => /^image:([A-Z2-7]{26})$/.exec(address)?.[1];

export const imageText = (i: { id: string; name: string }) => `![${i.name.replace(/[[\]\\*_`<>]/g, '\\$&')}](image:${i.id})`;

/** Takes an image out of a text, with the line that it was alone on. */
export const withoutImage = (text: string, id: string) =>
	text.replace(new RegExp(`(^|\\n)?!\\[(?:\\\\.|[^\\]\\\\])*\\]\\(image:${id}\\)(?=(\\n|$)?)`, 'g'), (_, start, end) => (start !== undefined && end !== undefined ? '' : (start ?? '')));
