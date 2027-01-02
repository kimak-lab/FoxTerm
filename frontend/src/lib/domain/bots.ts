import type { BotChange, BotChat, BotComparison, BotItem, BotRequest, BotSync, BotTool, BotView, Project } from './types.ts';
import { formatDate, formatTime, t, tm, tn, type Key } from './i18n/index.ts';

/** How many characters the name of a bot can have. */
export const NAME_LENGTH = 32;

/** What the picture of a bot can have, as the app knows them. */
export const COLORS = ['blue', 'green', 'amber', 'red', 'violet', 'pink', 'teal', 'gray'] as const satisfies readonly Key[];

/** What the user types as a name, made into one: the same rules hold for the names of terminals. */
export const tidyName = (text: string) =>
	text
		.normalize('NFD')
		.replace(/\p{M}/gu, '')
		.toLowerCase()
		.replace(/[\s_.-]+/g, '-')
		.replace(/[^a-z0-9-]/g, '')
		.replace(/-{2,}/g, '-')
		.replace(/^-/, '')
		.slice(0, NAME_LENGTH);

/** A name that is done. While the user types, it can still end with a hyphen. */
export const finishName = (text: string) => tidyName(text).replace(/-$/, '');

/** A name that no other bot has: reviewer, and then reviewer-2. */
export function freeName(name: string, taken: readonly string[]) {
	let free = name;
	for (let n = 2; taken.includes(free); n++) free = `${name}-${n}`;
	return free;
}

/** When something happened last with a bot. */
const lastUsed = (b: BotView) => b.chats?.[0]?.updated ?? b.created;

/** The ones that wait for the user come first, and then those that were used last. */
export const sortBots = (list: readonly BotView[]) =>
	[...list].sort((a, b) => Number(b.status === 'asking') - Number(a.status === 'asking') || Date.parse(lastUsed(b)) - Date.parse(lastUsed(a)) || a.name.localeCompare(b.name));

/** The chat to show when the user chooses a bot: the one that waits for them, or the last one. */
export const chatToOpen = (b: BotView): BotChat | undefined => b.chats?.find((c) => c.status === 'asking') ?? b.chats?.[0];

/** The time today, or else the day. */
export function whenText(at: string, now = new Date()) {
	const then = new Date(at);
	if (then.toDateString() === now.toDateString()) return formatTime(at);
	return formatDate(at, then.getFullYear() === now.getFullYear() ? { day: 'numeric', month: 'short' } : { dateStyle: 'medium' });
}

/** What a list says about a bot or a chat: what it does, or when that was. */
export function stateText(status: string, chat?: BotChat) {
	if (status === 'idle' && chat?.busy) return t('Working…');
	if (status === 'asking') return t('Needs you');
	if (status === 'working') return t('Working…');
	if (status === 'queued') return t('Waiting…');
	if (chat?.failed) return t('Failed|bot');
	return chat ? whenText(chat.updated) : '';
}

const wants: Record<string, Key> = {
	command: '{name} wants to run a command',
	read: '{name} wants to read something',
	search: '{name} wants to search',
	web: '{name} wants to use the web',
	edit: '{name} wants to change files'
};

/** The title of a request for permission. */
export function requestTitle(name: string, r: Pick<BotRequest, 'action' | 'name' | 'changes' | 'to'>) {
	const count = r.changes?.length ?? 0;
	if (r.to) return t('{name} wants to send a message to {session}', { name, session: r.to });
	if (r.action === 'edit' && count === 1) return t('{name} wants to change a file', { name });
	const key = wants[r.action];
	return key ? t(key, { name }) : t('{name} wants to use {tool}', { name, tool: r.name });
}

/** What a request is about, on one line. */
export const requestSummary = (r: BotRequest) => (r.to ? `${r.to}: ` : '') + r.text.split('\n')[0] || (r.changes ?? []).map((c) => c.path).join(', ') || r.name;

/** What the user has decided, before requestSummary. */
export function decidedText(r: BotRequest) {
	if (r.state === 'allowed') return t('Allowed');
	return r.state === 'refused' ? t('Denied') : t('Not allowed, because the bot stopped before you answered');
}

/** Tools that follow each other are shown as one row. */
export type Row = { kind: 'item'; id: number; item: BotItem } | { kind: 'tools'; id: number; items: BotItem[] };

/** The rows of a chat. What waits for the user is not one of them: it is shown where they write. */
export function rowsOf(items: readonly BotItem[]): Row[] {
	const rows: Row[] = [];
	for (const item of items) {
		if (item.kind === 'permission' && item.request?.state === 'open') continue;
		const last = rows.at(-1);
		if (item.kind !== 'used') rows.push({ kind: 'item', id: item.id, item });
		else if (last?.kind === 'tools') last.items.push(item);
		else rows.push({ kind: 'tools', id: item.id, items: [item] });
	}
	return rows;
}

/** What the bot did is one block, until it says something again. */
export type Block = { kind: 'item'; id: number; item: BotItem } | { kind: 'work'; id: number; rows: Row[] };

/** A message of the user, and all that the bot did and said for it. */
export interface Turn {
	id: number;
	asked?: BotItem;
	blocks: Block[];
}

export function turnsOf(items: readonly BotItem[]): Turn[] {
	const turns: Turn[] = [];
	for (const row of rowsOf(items)) {
		if (row.kind === 'item' && row.item.kind === 'asked') {
			turns.push({ id: row.id, asked: row.item, blocks: [] });
			continue;
		}
		if (!turns.length) turns.push({ id: row.id, blocks: [] });
		const { blocks } = turns.at(-1)!;
		const last = blocks.at(-1);
		// What the user has decided belongs to the tool it was about.
		if (row.kind === 'item' && row.item.kind !== 'permission') blocks.push({ kind: 'item', id: row.id, item: row.item });
		else if (last?.kind === 'work') last.rows.push(row);
		else blocks.push({ kind: 'work', id: row.id, rows: [row] });
	}
	return turns;
}

/** All that the bot said in a turn, as the Markdown it has written. */
export const answerOf = (turn: Turn) =>
	turn.blocks
		.flatMap((b) => (b.kind === 'item' && b.item.kind === 'said' ? [b.item.text ?? ''] : []))
		.join('\n\n')
		.trim();

/** The messages of agents in terminals that the bot has not been given yet. */
export const waitingMessages = (items: readonly BotItem[]) => items.filter((i) => i.kind === 'heard' && i.waiting);

/** The turns that the user has begun on another computer than the one before, with the name of that computer. */
export function movesOf(turns: readonly Turn[]) {
	const moves = new Map<number, string>();
	let before = '';
	for (const { id, asked } of turns) {
		const now = asked?.computer;
		if (!now) continue;
		if (before && now !== before) moves.set(id, now);
		before = now;
	}
	return moves;
}

/** What is different about the code of a chat that was on another computer. */
export function differences({ before, here }: BotComparison, computer: string): string[] {
	const out: string[] = [];
	if (before.work.changed) out.push(t('On {computer}, there are changes that are not committed. They are not here.', { computer }));
	if (before.work.commit && here.work.commit && before.work.commit !== here.work.commit)
		out.push(t('The code is at another commit: {there} on {computer}, and {here} here.', { there: before.work.commit.slice(0, 8), computer, here: here.work.commit.slice(0, 8) }));
	return out;
}

/** Why the server does not have the bots of this computer, or "". */
export function syncText(sync: BotSync, server: string): string {
	switch (sync.problem as string) {
		case '':
			return '';
		case 'silent':
			return t('{server} does not answer. FoxTerm tries again.', { server });
		case 'signed-out':
			return t('Sign in to {server} again, under Organizations in the settings.', { server });
		case 'old':
			return t('{server} is of an older version, which cannot keep bots. Ask whoever runs it to update it.', { server });
		case 'full':
			return t('There is no more room for your bots on {server}. Delete chats that you do not need.', { server });
		default:
			return t('{server} does not take your bots: {text}', { server, text: tm(sync.text) });
	}
}

/** Why a chat is not on the server, or "" if it is, or soon will be. */
export function localText(chat: BotChat, sync: BotSync, server: string): string {
	if (!sync.on || chat.computer) return '';
	switch (chat.local as string) {
		case 'server':
			return t('Only on this computer, because its project belongs to an organization on another server.');
		case 'full':
			return t('Only on this computer, because there is no more room on {server}.', { server });
		case 'refused':
			return t('Only on this computer, because {server} does not take it.', { server });
	}
	return chat.unsent && sync.problem ? `${t('Not on your other computers yet.')} ${syncText(sync, server)}` : '';
}

export const openRequests = (items: readonly BotItem[]) => items.filter((i) => i.kind === 'permission' && i.request?.state === 'open');

const counted: Record<string, [Key, Key]> = {
	read: ['read {count} file', 'read {count} files'],
	search: ['searched {count} time', 'searched {count} times'],
	edit: ['changed {count} file', 'changed {count} files'],
	command: ['ran {count} command', 'ran {count} commands'],
	web: ['used the web {count} time', 'used the web {count} times'],
	message: ['sent {count} message', 'sent {count} messages'],
	other: ['used {count} other tool', 'used {count} other tools']
};

/** What a row of tools did: "Read 3 files, ran 1 command". */
export function toolsText(tools: readonly BotTool[]) {
	const counts = new Map<string, number>();
	for (const tool of tools) {
		const action = tool.action in counted ? tool.action : 'other';
		// A command that was denied did not run, and one that was stopped may not have.
		if (tool.state !== 'denied' && tool.state !== 'stopped') counts.set(action, (counts.get(action) ?? 0) + (action === 'edit' ? Math.max(tool.changes?.length ?? 0, 1) : 1));
	}
	const parts = [...counts].map(([action, count]) => tn(count, ...counted[action]));
	const count = (state: string) => tools.filter((tool) => tool.state === state).length;
	if (count('denied')) parts.push(tn(count('denied'), '{count} was not allowed', '{count} were not allowed'));
	if (count('stopped')) parts.push(tn(count('stopped'), '{count} was stopped', '{count} were stopped'));
	const text = parts.join(', ');
	return text.charAt(0).toUpperCase() + text.slice(1);
}

const doing: Record<string, Key> = { read: 'Reads', search: 'Searches', edit: 'Changes', command: 'Runs', web: 'Looks up', message: 'Writes to', other: 'Uses' };

/** What one tool is about. */
export const toolDetail = (tool: BotTool) => tool.detail || (tool.changes ?? []).map((c) => c.path).join(', ') || tool.name;

/** What a tool does now, such as "Runs npm test". */
export const doingText = (tool: BotTool) => `${t(doing[tool.action] ?? 'Uses')} ${toolDetail(tool).split('\n')[0]}`;

const did: Record<string, Key> = { read: 'Read|did', search: 'Searched', edit: 'Changed|did', command: 'Ran', web: 'Looked up', message: 'Wrote to', other: 'Used' };

/** What a tool has done, in front of what it is about. It is "" for one that may not have done it. */
export const didText = (tool: BotTool) => (tool.state === 'done' ? t(did[tool.action] ?? 'Used') : '');

const states: Partial<Record<string, Key>> = { running: 'Running', failed: 'Failed|tool', denied: 'Not allowed', stopped: 'Stopped|tool' };

/** How a tool ended, or "" if that was as it should. */
export function toolState(tool: BotTool) {
	const key = states[tool.state];
	return key ? t(key) : '';
}

/** The items with the ones that are new or different. */
export function merged(items: readonly BotItem[], changed: readonly BotItem[]): BotItem[] {
	const out = [...items];
	for (const item of changed) {
		const at = out.findLastIndex((i) => i.id <= item.id);
		if (at >= 0 && out[at].id === item.id) out[at] = item;
		else out.splice(at + 1, 0, item);
	}
	return out;
}

/** What to tell the user about a turn that did not come to its end. */
export function failureText(why: string, cli: string): string {
	switch (why) {
		case 'missing':
			return t('{cli} is not installed on this computer, or FoxTerm cannot find it. Choose the program in the settings.', { cli });
		case 'sign-in':
			return t('You are not signed in to {cli}. Open a terminal with it, sign in there, and try again.', { cli });
		case 'limit':
			return t('{cli} says that your limit is used up. Try again later.', { cli });
		case 'lost':
			return t('{cli} does not have this conversation anymore. Start a new chat.', { cli });
		default:
			return t('{cli} has stopped with an error.', { cli });
	}
}

/** Why a chat is only for reading. */
export const closedText = (closed: string) =>
	closed === 'moved' ? t('The project has another folder now, so this chat is only for reading.') : t('The project is no longer in FoxTerm, so this chat is only for reading.');

/** A line of a diff. Text of a gap says what is between two parts. */
export type PatchRow = { kind: 'same' | 'added' | 'removed' | 'part'; text: string };

/** The lines of a unified diff of one file. */
export function patchRows(diff: string): PatchRow[] {
	const lines = diff.split('\n');
	if (lines.at(-1) === '') lines.pop();
	const rows: PatchRow[] = [];
	let inside = !lines.some((line) => line.startsWith('@@'));
	for (const line of lines) {
		if (line.startsWith('@@')) {
			inside = true;
			rows.push({ kind: 'part', text: line });
		} else if (!inside) {
			rows.push({ kind: 'part', text: line });
		} else if (line.startsWith('+')) rows.push({ kind: 'added', text: line.slice(1) });
		else if (line.startsWith('-')) rows.push({ kind: 'removed', text: line.slice(1) });
		else if (line.startsWith('\\')) rows.push({ kind: 'part', text: line });
		else rows.push({ kind: 'same', text: line.startsWith(' ') ? line.slice(1) : line });
	}
	return rows;
}

const changeKeys: Record<string, Key> = { add: 'New file', update: 'Changes', delete: 'Deletes', write: 'Writes all of' };

/** What happens to a file, before its path. */
export const changeText = (c: BotChange) => t(changeKeys[c.kind] ?? 'Changes');

/** The project that a new chat works in: the one that the user looks at, if it is on this computer. */
export const firstPlace = (local: readonly Project[], shown?: Project) => (shown && local.some((p) => p.id === shown.id) ? shown.id : '');

/** What the user decides in one place, with the words for what each AI CLI does then. */
export const modes = (kind: string): { value: string; label: string; short: string; help: string }[] => [
	{
		value: 'manual',
		label: t('Ask before changing anything'),
		short: t('asks first'),
		help: kind === 'codex' ? t('It reads, and runs commands that cannot change anything, without asking.') : t('It reads files without asking.')
	},
	kind === 'codex'
		? {
				value: 'acceptEdits',
				label: t('Edit and run commands in the folder without asking'),
				short: t('works in its folder without asking'),
				help: t('It asks for the rest, such as the internet and other folders.')
			}
		: { value: 'acceptEdits', label: t('Edit files without asking'), short: t('edits without asking'), help: t('It asks for the rest, such as running commands.') }
];

/** A bot to begin with. */
export const examples = (): { name: string; color: string; title: string; text: string; role: string }[] => [
	{
		name: 'reviewer',
		color: 'blue',
		title: t('Reviewer'),
		text: t('Looks for bugs in your changes.'),
		role: t(
			'Review the changes in the project that are not committed yet, unless I name others. Look for bugs first, then for missing tests, and for style last. For each problem, give the file and the line, what goes wrong, and how to fix it. Do not change anything yourself.'
		)
	},
	{
		name: 'tester',
		color: 'green',
		title: t('Tester'),
		text: t('Writes tests, and runs them.'),
		role: t('Write tests for the part that I name, in the way that the project already tests. Cover the cases that are likely to break. Run them, and tell me what failed and why. Do not change the code under test without asking me first.')
	},
	{
		name: 'explainer',
		color: 'violet',
		title: t('Explainer'),
		text: t('Explains code in simple words.'),
		role: t('Explain how the code works, in simple words and with short examples. Begin with the big picture, then the details that matter. Name the files that I should open. Do not change anything.')
	}
];
