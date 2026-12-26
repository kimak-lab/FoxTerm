/** What happens in the page after a click on a notification. */

/** The terminal that the clicked notification is about, by project and name: its ID can have changed. */
export interface Target {
	projectId: string;
	name: string;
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
