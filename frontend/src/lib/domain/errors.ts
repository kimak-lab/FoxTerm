/** What to show the user about an error. */
export function errorText(e: unknown) {
	return e instanceof Error ? e.message : String(e);
}
