type Key = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'shiftKey' | 'altKey' | 'metaKey'>;

/**
 * Whether the app sends Alt+Backspace for this key to delete a word, because the ^H that xterm.js
 * sends for Ctrl+Backspace deletes only one character. A shell on Windows keeps the ^H: ConPTY reads
 * it as Ctrl+Backspace, which deletes a word in PowerShell, where Alt+Backspace does not.
 */
export function sendsAltBackspace(e: Key, shell: boolean, windows: boolean): boolean {
	if (shell && windows) return false;
	return e.key === 'Backspace' && e.ctrlKey && !e.shiftKey && !e.altKey && !e.metaKey;
}
