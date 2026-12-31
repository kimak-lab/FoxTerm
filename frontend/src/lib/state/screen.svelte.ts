import { Stream } from '#lib/infra/desktop.ts';
import { t } from '#lib/domain/i18n/index.ts';
import { addInput, decoderProblem, failures, readScreenMessage, type FileMove, type Pointer, type ScreenInput, type ScreenNews, type ScreenPicture } from '#lib/domain/screen.ts';

/** How long moves wait for more of them. Keys and buttons do not wait. */
const MOVE_EVERY = 8;
const POINT_EVERY = 40;
/** How long the desktop has to hand over its keys. It does not tell when the user refuses. */
const KEYS_WITHIN = 1000;

/** The screen of another computer, for a window that shows nothing else. */
export class RemoteScreen {
	news = $state.raw<ScreenNews>();
	/** Where the others point. */
	pointers = $state.raw<Pointer[]>([]);
	/** How long a message takes to the other computer and back, in milliseconds. */
	delay = $state(0);
	/** Files on their way between the two computers. */
	moves = $state.raw<FileMove[]>([]);
	/** What did not work. */
	notice = $state('');
	/** This window gets the keys that the desktop usually takes itself, such as Super and Alt+Tab. */
	hasKeys = $state(false);
	/** The desktop has taken them back, as with Super+Escape in GNOME. */
	lostKeys = $state(false);
	/** The desktop keeps them, so there has to be another way to send them. It stays while they are not wanted. */
	needsSendKeys = $state(false);
	/** Says why there is nothing more to see, in the language of the page at that time. */
	#failed = $state.raw<() => string>();
	/** The size of what is shown, or 0 while there is nothing to see. */
	size = $state.raw({ width: 0, height: 0 });

	get failed() {
		return this.#failed?.() ?? '';
	}

	readonly info = $derived(this.news?.status === 'on' ? this.news.screen : undefined);
	readonly you = $derived(this.info?.viewers.find((v) => v.you));
	readonly controlling = $derived(!!this.you && this.info?.holder === this.you.id);

	#stream?: ReturnType<typeof Stream>;
	#ready = false;
	#canvas?: HTMLCanvasElement;
	#paint: CanvasRenderingContext2D | null = null;
	#decoder?: VideoDecoder;
	/** The pictures that the decoder has, by their number, with the size that is shown. */
	#decoding = new Map<number, { width: number; height: number }>();
	#seq = 0;
	/** The next picture has to be one that needs no other one. */
	#needsKey = true;
	#tooMany = failures();

	#inputs: ScreenInput[] = [];
	#inputTimer?: ReturnType<typeof setTimeout>;
	#point?: { x: number; y: number; away?: boolean };
	#pointTimer?: ReturnType<typeof setTimeout>;
	#wantsKeys = false;
	#keysTimer?: ReturnType<typeof setTimeout>;

	/** Connects, and draws on a canvas. Returns a function that ends it. */
	connect(canvas: HTMLCanvasElement) {
		this.#canvas = canvas;
		// Nothing shines through, and the picture may be drawn before the rest of the page.
		this.#paint = canvas.getContext('2d', { alpha: false });
		const stream = Stream('screen');
		stream.binaryType = 'arraybuffer';
		stream.onopen = () => {
			this.#ready = true;
			this.#tellVisible();
		};
		stream.onmessage = (e: MessageEvent) => this.#receive(new Uint8Array(e.data));
		stream.onclose = () => {
			this.#ready = false;
			this.#forget();
			this.#failed ??= () => t('The connection has ended. Close this window and open the screen again.');
		};
		this.#stream = stream;
		const visible = () => this.#tellVisible();
		document.addEventListener('visibilitychange', visible);
		return () => {
			document.removeEventListener('visibilitychange', visible);
			clearTimeout(this.#inputTimer);
			clearTimeout(this.#pointTimer);
			clearTimeout(this.#keysTimer);
			stream.onclose = null;
			stream.close();
			this.#ready = false;
			this.#forget();
		};
	}

	retry() {
		this.notice = '';
		this.#send({ type: 'retry' });
	}

	control(take: boolean) {
		this.notice = '';
		if (take) this.point();
		else this.input({ kind: 'release' });
		this.#send({ type: 'control', take });
	}

	/** Asks the desktop for the keys that it usually takes itself, or gives them back. */
	takeKeys(take: boolean) {
		if (take === this.#wantsKeys) return;
		this.#wantsKeys = take;
		this.hasKeys = this.lostKeys = false;
		clearTimeout(this.#keysTimer);
		if (take) this.#keysTimer = setTimeout(() => (this.needsSendKeys = true), KEYS_WITHIN);
		this.#send({ type: 'keys', take });
	}

	/** Asks again for keys that the desktop has taken back. Not after the user has refused. */
	takeLostKeys() {
		if (!this.lostKeys) return;
		this.#wantsKeys = false;
		this.takeKeys(true);
	}

	#gotKeys(got: boolean) {
		if (!this.#wantsKeys) return;
		clearTimeout(this.#keysTimer);
		this.lostKeys = this.hasKeys && !got;
		this.hasKeys = got;
		this.needsSendKeys = !got;
	}

	/** Lets files go on, or cancels them. */
	answerMove(id: number, take: boolean) {
		this.#send({ type: 'move', id, take });
	}

	/** Does something on the other computer. The app and the host ignore it without control. */
	input(...list: ScreenInput[]) {
		if (!this.controlling) return;
		for (const one of list) addInput(this.#inputs, one);
		if (this.#inputs.every((i) => i.kind === 'move' || i.kind === 'wheel')) {
			this.#inputTimer ??= setTimeout(() => this.#flush(), MOVE_EVERY);
		} else this.#flush();
	}

	/** Shows the others where the mouse is, or nowhere. */
	point(at?: { x: number; y: number }) {
		this.#point = at ?? { x: 0, y: 0, away: true };
		if (at) this.#pointTimer ??= setTimeout(() => this.#flushPoint(), POINT_EVERY);
		else this.#flushPoint();
	}

	#flush() {
		clearTimeout(this.#inputTimer);
		this.#inputTimer = undefined;
		if (this.#inputs.length) this.#send({ type: 'input', inputs: this.#inputs });
		this.#inputs = [];
	}

	#flushPoint() {
		clearTimeout(this.#pointTimer);
		this.#pointTimer = undefined;
		if (this.#point) this.#send({ type: 'pointer', ...this.#point });
		this.#point = undefined;
	}

	#send(message: Record<string, unknown>) {
		if (this.#ready) this.#stream?.send(JSON.stringify(message));
	}

	#tellVisible() {
		this.#send({ type: 'visible', visible: document.visibilityState === 'visible' });
	}

	#receive(data: Uint8Array) {
		const message = readScreenMessage(data);
		switch (message?.type) {
			case 'picture':
				this.#decode(message);
				break;
			case 'state':
				if (message.status !== 'on') this.#forget();
				this.news = message;
				break;
			case 'pointers':
				this.pointers = message.pointers ?? [];
				break;
			case 'delay':
				this.delay = message.delay;
				break;
			case 'moves':
				this.moves = message.moves ?? [];
				break;
			case 'keys':
				this.#gotKeys(!!message.got);
				break;
			case 'notice':
				this.notice = message.message;
				break;
		}
	}

	/** Lets go of what belongs to a connection that has ended. */
	#forget() {
		this.#dropDecoder();
		this.takeKeys(false);
		this.#inputs = [];
		this.moves = [];
		this.pointers = [];
		this.delay = 0;
		this.size = { width: 0, height: 0 };
	}

	#dropDecoder() {
		const decoder = this.#decoder;
		this.#decoder = undefined;
		this.#needsKey = true;
		if (decoder && decoder.state !== 'closed') decoder.close();
		// The app counts what is not drawn yet, and stops sending when it is too much.
		for (let n = this.#decoding.size; n > 0; n--) this.#send({ type: 'drawn' });
		this.#decoding.clear();
	}

	#decode({ key, width, height, data }: ScreenPicture) {
		if (this.failed || (this.#needsKey && !key)) return this.#send({ type: 'drawn' });
		const seq = ++this.#seq;
		try {
			this.#decoder ??= this.#newDecoder();
			this.#decoding.set(seq, { width, height });
			this.#decoder.decode(new EncodedVideoChunk({ type: key ? 'key' : 'delta', timestamp: seq * 1000, data }));
			this.#needsKey = false;
		} catch (e) {
			if (!this.#decoding.has(seq)) this.#send({ type: 'drawn' });
			this.#broken(e);
		}
	}

	#newDecoder() {
		if (typeof VideoDecoder === 'undefined') throw new Error('no VideoDecoder');
		const decoder: VideoDecoder = new VideoDecoder({
			output: (frame) => {
				const seq = Math.round(frame.timestamp / 1000);
				const size = this.#decoding.get(seq);
				if (this.#decoder === decoder && size) this.#draw(frame, size);
				// At once: there are only so many frames, and the decoder waits for them.
				frame.close();
				if (this.#decoder === decoder && this.#decoding.delete(seq)) this.#send({ type: 'drawn' });
			},
			error: (e) => {
				if (this.#decoder === decoder) this.#broken(e);
			}
		});
		decoder.configure({ codec: 'vp8', optimizeForLatency: true });
		return decoder;
	}

	/** Goes on with the next picture that needs no other one, unless that does not help. */
	#broken(error: unknown) {
		console.error('the video cannot be decoded', error);
		this.#dropDecoder();
		const supported = typeof VideoDecoder !== 'undefined';
		if (!supported || this.#tooMany(performance.now())) {
			this.#failed = () => decoderProblem(error, supported);
			this.size = { width: 0, height: 0 };
		}
	}

	#draw(frame: VideoFrame, { width, height }: { width: number; height: number }) {
		const canvas = this.#canvas;
		if (!canvas) return;
		width = Math.min(width || frame.displayWidth, frame.displayWidth);
		height = Math.min(height || frame.displayHeight, frame.displayHeight);
		if (canvas.width !== width || canvas.height !== height) {
			canvas.width = width;
			canvas.height = height;
		}
		if (this.size.width !== width || this.size.height !== height) this.size = { width, height };
		// What is beyond the canvas is not part of the window that is shared.
		this.#paint?.drawImage(frame, 0, 0);
	}
}
