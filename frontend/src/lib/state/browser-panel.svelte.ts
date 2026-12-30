import { Clipboard, Stream } from '#lib/infra/desktop.ts';
import { jpegURL, readMessage, tooLongToPaste, type PanelState } from '#lib/domain/browser-panel.ts';
import { errorText } from '#lib/domain/errors.ts';
import { t, tm } from '#lib/domain/i18n/index.ts';

const WIDTH_KEY = 'browser-panel-width';
const PROFILE_KEY = 'foxterm.browser-panel.profile';
const DEFAULT_WIDTH = 40;

/**
 * The browser panel. The connection to the app is kept here and not by the component, so that the web
 * page stays as it is while the settings hide the panel. The app only sends pictures of the page, which
 * are drawn on the canvas of the component: nothing of the page is ever part of the window.
 */
class BrowserPanel {
	open = $state(false);
	/** Whether the panel is over the terminals. */
	maximized = $state(false);
	/** The share of the space that the panel takes, in percent. Only this window needs it. */
	width = Number(localStorage.getItem(WIDTH_KEY)) || DEFAULT_WIDTH;
	/** The ID of the profile whose browser is shown. */
	profile = $state(localStorage.getItem(PROFILE_KEY) ?? '');
	/** What the app says about the browser, while there is one. */
	state = $state.raw<PanelState>();
	/** What did not work. */
	notice = $state('');
	/** Why there is no browser any more. */
	closed = $state('');
	/** Whether there is a picture of the page to see. */
	drawn = $state(false);

	/** The connection, and whether it can be written to. */
	#stream?: ReturnType<typeof Stream>;
	#ready = false;
	/** The browser is to be asked for, at this address if one is given, once that can be done. */
	#wanted?: { address: string };
	#size?: { width: number; height: number };
	#canvas?: HTMLCanvasElement;
	#picture?: HTMLImageElement;
	/** The number of the last picture that was drawn: a late one is not drawn over a newer one. */
	#seq = 0;
	/** Changes when there is nothing left of the browser, so that a picture on its way is dropped. */
	#generation = 0;
	/** Whether the component says that the picture can be seen, and what the app has been told. */
	#seen = false;
	#told = true;

	constructor() {
		document.addEventListener('visibilitychange', () => this.#tellVisible());
	}

	/** Opens the panel. Its component then asks for the browser of a profile. */
	start() {
		this.open = true;
	}

	/** Lets go of the browser, which the app then closes unless an agent or a window of the user has it. */
	close() {
		this.#disconnect();
		this.open = this.maximized = false;
		this.#wanted = undefined;
		this.#forget();
		this.notice = this.closed = '';
	}

	/** Shows the browser of another profile. */
	show(profile: string) {
		this.profile = profile;
		localStorage.setItem(PROFILE_KEY, profile);
		this.#forget();
		this.notice = '';
		this.load();
	}

	/** Asks for the browser, which starts it if it does not run, and goes to the address if there is one. */
	load(address = '') {
		if (!this.open || !this.profile) return;
		this.closed = this.notice = '';
		this.#wanted = { address };
		this.#connect();
		this.#ask();
	}

	navigate(address: string) {
		if (this.state) this.#send({ type: 'navigate', address });
		else this.load(address);
	}

	/** Sends a message of panel.go. It is dropped while there is no connection. */
	send(message: Record<string, unknown>) {
		if (this.state) this.#send(message);
	}

	paste(text: string) {
		if (!text) return;
		if (tooLongToPaste(text)) this.notice = t('The text is too long to paste here.');
		else this.send({ type: 'paste', text });
	}

	/** The size of the space for the picture, in CSS pixels. */
	resize(width: number, height: number) {
		width = Math.round(width);
		height = Math.round(height);
		// Nothing has a size while it is not laid out.
		if (width < 1 || height < 1 || (width === this.#size?.width && height === this.#size.height)) return;
		this.#size = { width, height };
		if (this.#wanted) this.#ask();
		else this.send({ type: 'resize', width, height });
	}

	/** Draws the pictures on the canvas, until the function that it returns is called. */
	attach(canvas: HTMLCanvasElement) {
		this.#canvas = canvas;
		this.#draw();
		return () => {
			if (this.#canvas !== canvas) return;
			this.#canvas = undefined;
			this.seen(false);
		};
	}

	/** Without pictures that can be seen, the app sends none. */
	seen(seen: boolean) {
		this.#seen = seen;
		this.#tellVisible();
	}

	resizeShare(width: number) {
		this.width = width;
		localStorage.setItem(WIDTH_KEY, String(Math.round(width * 10) / 10));
	}

	#connect() {
		if (this.#stream) return;
		const stream = Stream('browser-panel');
		// The default of the desktop window, but not of the WebSocket of a server build.
		stream.binaryType = 'arraybuffer';
		stream.onopen = () => {
			if (this.#stream !== stream) return;
			this.#ready = true;
			this.#told = true;
			this.#tellVisible();
			this.#ask();
		};
		stream.onmessage = (e: MessageEvent) => {
			if (this.#stream === stream) void this.#receive(new Uint8Array(e.data));
		};
		stream.onclose = () => {
			if (this.#stream !== stream) return;
			this.#disconnect();
			this.#forget();
			this.closed = t('The connection to the browser has ended.');
		};
		this.#stream = stream;
	}

	#disconnect() {
		const stream = this.#stream;
		this.#stream = undefined;
		this.#ready = false;
		stream?.close();
	}

	#send(message: Record<string, unknown>) {
		if (this.#ready) this.#stream?.send(JSON.stringify(message));
	}

	#ask() {
		if (!this.#ready || !this.#wanted || !this.#size) return;
		this.#send({ type: 'open', profile: this.profile, address: this.#wanted.address, ...this.#size });
		this.#wanted = undefined;
	}

	#tellVisible() {
		const visible = this.#seen && document.visibilityState === 'visible';
		if (!this.#ready || visible === this.#told) return;
		this.#told = visible;
		this.#send({ type: 'visible', visible });
	}

	#forget() {
		this.#generation++;
		this.state = undefined;
		this.#picture = undefined;
		this.drawn = false;
	}

	async #receive(data: Uint8Array) {
		const message = readMessage(data);
		if (!message) return;
		switch (message.type) {
			case 'picture':
				return this.#decode(message.seq, message.jpeg);
			case 'state':
				// One of the profile that was shown before can still be on its way.
				if (message.profile === this.profile) this.state = message;
				break;
			case 'notice':
				this.notice = tm(message.text);
				break;
			case 'closed':
				this.#forget();
				this.closed = tm(message.text);
				break;
			case 'copied':
				try {
					await Clipboard.SetText(message.text);
				} catch (e) {
					this.notice = errorText(e);
				}
				break;
		}
	}

	async #decode(seq: number, jpeg: Uint8Array) {
		const stream = this.#stream;
		const generation = this.#generation;
		try {
			// What is not a JPEG that the window can read fails here: nothing else is done with it.
			const picture = new Image();
			picture.src = jpegURL(jpeg);
			await picture.decode();
			// Decoding can finish in another order. The numbers start again with each connection.
			if (this.#generation !== generation || (seq <= this.#seq && this.#picture)) return;
			this.#seq = seq;
			this.#picture = picture;
			this.#draw();
		} catch {
			// Not a picture that the window can read.
		} finally {
			// Every picture is answered, or the browser waits.
			if (this.#stream === stream) this.#send({ type: 'ack' });
		}
	}

	#draw() {
		const canvas = this.#canvas;
		const picture = this.#picture;
		if (!canvas || !picture) return;
		// Setting a size clears the canvas, even the same one.
		if (canvas.width !== picture.naturalWidth) canvas.width = picture.naturalWidth;
		if (canvas.height !== picture.naturalHeight) canvas.height = picture.naturalHeight;
		canvas.getContext('2d')?.drawImage(picture, 0, 0);
		this.drawn = true;
	}
}

export const browserPanel = new BrowserPanel();
