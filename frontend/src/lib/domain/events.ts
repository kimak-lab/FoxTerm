// The data of the events that the generated types do not have, as the services of the app send it.

/** The data of the "files-changed" event. */
export interface FileChanges {
	projectId: string;
	/** gone tells that there is no folder or file to read at the path anymore. */
	changes: { path: string; folder: boolean; gone: boolean }[];
}

/** The data of the "language-changed" event. */
export interface LanguageChange {
	projectId: string;
	/** The errors of the file that is shown have to be asked again. */
	diagnostics: boolean;
}
