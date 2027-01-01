/** What happens in the page after a click on a notification. */

/** The terminal that the clicked notification is about, by project and name: its ID can have changed. */
export interface Target {
	projectId: string;
	name: string;
	/** The ID of the chat if it is about a bot. There is no terminal then. */
	chat?: string;
}

/** What the page can do for a click. None of it types into a terminal or answers a question. */
export interface Page<T> {
	projects: readonly { id: string; terminals?: readonly T[] | null }[];
	closeSettings(): void;
	/** Shows a project. */
	show(projectId: string): void;
	/** Shows a terminal, and its project. */
	select(t: T): void;
}

/**
 * Shows the terminal of a notification, or its project if the terminal is gone. It returns the terminal
 * that it shows. Without the project, the page stays as it is.
 */
export function openTarget<T extends { name: string }>(target: Target, page: Page<T>): T | undefined {
	const project = page.projects.find((p) => p.id === target.projectId);
	if (!project) return;
	page.closeSettings();
	const terminal = project.terminals?.find((t) => t.name === target.name);
	if (terminal) page.select(terminal);
	else page.show(project.id);
	return terminal;
}

/** What an agent wants the window to show. */
export interface AgentShow extends Target {
	maximize: boolean;
}

/** How long the user counts as typing after the last key. */
export const TYPING = 5000;

/** What the user is doing in the window. The times are in milliseconds. */
export interface Activity {
	now: number;
	/** When a key was last pressed, 0 for never. */
	key: number;
	/** They look at the settings or a wiki. */
	away: boolean;
	dialogOpen: boolean;
	following: boolean;
}

/** Whether an agent may change what the window shows. Otherwise the user could type into something else than they think, or lose their place. */
export const mayShow = (a: Activity) => !(a.away || a.dialogOpen || a.following || (a.key > 0 && a.now - a.key < TYPING));
