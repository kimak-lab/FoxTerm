/**
 * The rules of the browser panel that need no page: reading the messages of the app, and turning the
 * keys and the mouse of the user into the messages for it. The messages are those of
 * internal/infra/browser/panel.go.
 */

export interface PanelTab {
	id: string;
	title: string;
	address: string;
}

export interface PanelState {
	type: 'state';
	profile: string;
	tabs: PanelTab[];
	tab: string;
	canBack: boolean;
	canForward: boolean;
	loading: boolean;
	/** The browser does not draw the tab, because another one is in front. */
	background: boolean;
	/** The browser has a window of its own too. */
	window: boolean;
	forAgents: boolean;
	/** Sessions of agents have used this browser and have not ended. */
	shared: boolean;
	/** The session that is connected at this moment, "" if none is. */
	agent: string;
	/** A dialog of the web page. Its message is the page's own text. */
	dialog: { kind: string; message: string } | null;
}

export interface PanelNews {
	type: 'notice' | 'closed' | 'copied';
	text: string;
}

export type PanelMessage = PanelState | PanelNews | { type: 'picture'; seq: number; jpeg: Uint8Array };

/** Reads a binary message of the app. Returns nothing for what is not one. */
export function readMessage(data: Uint8Array): PanelMessage | undefined {
	if (data[0] === 1 && data.length > 5) {
		const seq = new DataView(data.buffer, data.byteOffset + 1, 4).getUint32(0);
		return { type: 'picture', seq, jpeg: data.subarray(5) };
	}
	if (data[0] !== 0) return;
	try {
		const message = JSON.parse(new TextDecoder().decode(data.subarray(1)));
		if (['state', 'notice', 'closed', 'copied'].includes(message?.type)) return message;
	} catch {
		// Not for the panel.
	}
}

type Modified = Pick<KeyboardEvent, 'ctrlKey' | 'shiftKey' | 'altKey' | 'metaKey'>;

/** As the Modifiers of a message: 1 for Alt, 2 for Control, 4 for Meta, and 8 for Shift. */
export const modifiersOf = (e: Modified) => (e.altKey ? 1 : 0) | (e.ctrlKey ? 2 : 0) | (e.metaKey ? 4 : 0) | (e.shiftKey ? 8 : 0);

/**
 * What a key that is pressed in the web page does:
 * - compose: it belongs to an input method or a dead key, which puts in the text itself.
 * - leave: the keyboard goes back to the app, to the address field.
 * - paste: the window of the app pastes, so that only the user can give the clipboard to a page.
 * - copy, cut: the selected text of the page goes to the clipboard. A cut also sends the key.
 * - send: the page gets the key.
 */
export type KeyAction = 'compose' | 'leave' | 'paste' | 'copy' | 'cut' | 'send';

export function keyAction(e: Modified & Pick<KeyboardEvent, 'key' | 'code' | 'keyCode' | 'isComposing'>): KeyAction {
	if (e.isComposing || e.keyCode === 229 || e.key === 'Dead' || e.key === 'Process' || e.key === 'Unidentified') return 'compose';
	const command = (e.ctrlKey || e.metaKey) && !e.altKey;
	const key = e.key.toLowerCase();
	// F6 is the key of browsers and desktops for the next part of a window. A page cannot keep either one.
	if (e.key === 'F6' && !e.ctrlKey && !e.metaKey && !e.altKey) return 'leave';
	if (command && !e.shiftKey && key === 'l') return 'leave';
	if ((command && (key === 'v' || e.code === 'KeyV')) || (e.shiftKey && e.key === 'Insert') || e.key === 'Paste') return 'paste';
	if (command && (key === 'c' || e.key === 'Insert')) return 'copy';
	if (command && !e.shiftKey && key === 'x') return 'cut';
	return 'send';
}

/**
 * What tells that a key that goes up is one that went down. Without a code, as with some ways of input,
 * the key itself has to do.
 */
export const heldKey = (e: Pick<KeyboardEvent, 'key' | 'code'>) =>
	e.code && e.code !== 'Unidentified' ? e.code : e.key.toLowerCase();

const BUTTONS = ['left', 'middle', 'right', 'back', 'forward'] as const;
/** The bit of each button in MouseEvent.buttons, by MouseEvent.button. */
const BITS = [1, 4, 2, 8, 16];

export const buttonName = (button: number) => BUTTONS[button] ?? 'none';
export const buttonBit = (button: number) => BITS[button] ?? 0;

/** The button that a move drags with, of those that are held. */
export const draggedWith = (held: number) => (held & 1 ? 'left' : held & 4 ? 'middle' : held & 2 ? 'right' : 'none');

/** Where on the picture, in its own pixels, a point of the window is. box is where the picture is drawn. */
export function picturePoint(
	client: { clientX: number; clientY: number },
	box: { left: number; top: number; width: number; height: number },
	picture: { width: number; height: number }
) {
	const on = (at: number, drawn: number, size: number) => (drawn > 0 ? Math.min(Math.max((at * size) / drawn, 0), size) : 0);
	return { x: on(client.clientX - box.left, box.width, picture.width), y: on(client.clientY - box.top, box.height, picture.height) };
}

/** The distance that a turn of the wheel scrolls, in pixels. page is the height of the panel. */
export function wheelPixels(delta: number, mode: number, page: number) {
	return mode === 1 ? delta * 40 : mode === 2 ? delta * page : delta;
}

/** The largest text that the app pastes, in bytes. */
export const MAX_PASTE = 256 << 10;

export const tooLongToPaste = (text: string) => text.length > MAX_PASTE || new TextEncoder().encode(text).length > MAX_PASTE;

/**
 * The picture as a data URL, which the content security policy lets an image load. createImageBitmap
 * of a Blob is not used: in WebKitGTK, the memory of the page grew with every picture.
 */
export function jpegURL(jpeg: Uint8Array) {
	let text = '';
	// In parts, because a function takes only so many arguments.
	for (let i = 0; i < jpeg.length; i += 0x8000) text += String.fromCharCode(...jpeg.subarray(i, i + 0x8000));
	return `data:image/jpeg;base64,${btoa(text)}`;
}

/** An empty tab has no address worth showing. */
export const shownAddress = (address: string | undefined) => (!address || address === 'about:blank' ? '' : address);

/** What Open in window can give to the browser: only web pages. */
export const isWebAddress = (address: string) => /^https?:\/\//i.test(address);
