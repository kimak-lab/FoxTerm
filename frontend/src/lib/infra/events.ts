import { Events, Updater } from '@wailsio/runtime';
import type { News } from '#lib/domain/control.ts';
import type { BotUpdate, FileChanges, FilesDropped, LanguageChange } from '#lib/domain/events.ts';
import type { Place } from '#lib/domain/focus.ts';
import type { AgentShow, Target } from '#lib/domain/open.ts';
import type { BotOverview, BrowserUse, CheckOverview, Computer, Control, DraftState, EditorConnections, Project, SettingsState, Someone, TeamComputer, Update } from '#lib/domain/types.ts';
import type { Output } from '#lib/domain/updates.ts';

/** Lists by computer, "" for this one. */
type ByComputer<T> = Partial<Record<string, T[] | null>> | null;

/** What the app sends with each event. A list or map that is empty can be null. */
interface AppEvents {
	/** Something on a board has changed. */
	board: Place;
	/** How many issues and images of an export are written. */
	'board-export': { done: number; all: number };
	/** The bots and their chats have changed. */
	bots: BotOverview;
	/** There is more in the chat that the page has opened. */
	'bot-chat': BotUpdate;
	'browser-uses': BrowserUse[] | null;
	/** The checks of projects have changed, or which sessions show them. */
	checks: CheckOverview;
	control: ByComputer<Control>;
	'control-news': News;
	draft: DraftState;
	editors: EditorConnections;
	'files-changed': FileChanges;
	'files-dropped': FilesDropped;
	'language-changed': LanguageChange;
	'open-terminal': Target;
	'org-computers': TeamComputer[] | null;
	/** An agent has chosen the organization that the window shows. */
	'organization-shown': Place;
	organizations: null;
	output: Output;
	'pairing-code': string;
	presence: ByComputer<Someone>;
	projects: Project[] | null;
	'remote-access': null;
	'remote-computers': Computer[] | null;
	/** An agent wants the window to show a session. */
	'session-shown': AgentShow;
	settings: SettingsState;
	update: Update | null;
	/** Something in a wiki has changed. */
	wiki: { account: string; org: string };
	/** An agent wants to change a page, or does not anymore. */
	'wiki-questions': null;
	/** How many pages of an import the server has. */
	'wiki-import': { id: string; done: number; all: number };
}

/** Calls handler for each event of the app with this name. Returns a function that stops it. */
export const on = <K extends keyof AppEvents>(name: K, handler: (e: { data: AppEvents[K] }) => void): (() => void) => Events.On(name, handler);

/** How much of an update has been downloaded. total is 0 if that is not known. */
export const onUpdateProgress = (handler: (e: { data: { written: number; total: number } }) => void): (() => void) =>
	Events.On(Updater.Events.DownloadProgress, handler);

/** An update is ready, and the app restarts with it. */
export const onUpdateReady = (handler: () => void): (() => void) => Events.On(Updater.Events.UpdateReady, handler);
