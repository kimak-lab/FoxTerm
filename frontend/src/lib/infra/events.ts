import { Events, Updater } from '@wailsio/runtime';
import type { News } from '#lib/domain/control.ts';
import type { FileChanges, FilesDropped, LanguageChange } from '#lib/domain/events.ts';
import type { Place } from '#lib/domain/focus.ts';
import type { AgentShow, Target } from '#lib/domain/open.ts';
import type { BrowserUse, CommentCount, Computer, Control, DraftState, EditorConnections, Project, SettingsState, Someone, TeamComputer, Update } from '#lib/domain/types.ts';
import type { Output } from '#lib/domain/updates.ts';

/** Lists by computer, "" for this one. */
type ByComputer<T> = Partial<Record<string, T[] | null>> | null;

/** What the app sends with each event. A list or map that is empty can be null. */
interface AppEvents {
	'browser-uses': BrowserUse[] | null;
	comments: ByComputer<CommentCount>;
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
}

/** Calls handler for each event of the app with this name. Returns a function that stops it. */
export const on = <K extends keyof AppEvents>(name: K, handler: (e: { data: AppEvents[K] }) => void): (() => void) => Events.On(name, handler);

/** How much of an update has been downloaded. total is 0 if that is not known. */
export const onUpdateProgress = (handler: (e: { data: { written: number; total: number } }) => void): (() => void) =>
	Events.On(Updater.Events.DownloadProgress, handler);

/** An update is ready, and the app restarts with it. */
export const onUpdateReady = (handler: () => void): (() => void) => Events.On(Updater.Events.UpdateReady, handler);
