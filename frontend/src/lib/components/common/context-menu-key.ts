/** Whether a key asks for the context menu. The webview only sends a contextmenu event for the mouse. */
export const asksForMenu = (e: KeyboardEvent) => e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey);

/** Opens the context menu of an element, below it or below a part of it. */
export function openMenu(trigger: HTMLElement, part: Element = trigger) {
	const box = part.getBoundingClientRect();
	trigger.dispatchEvent(
		new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: box.left + 8, clientY: box.bottom })
	);
}
