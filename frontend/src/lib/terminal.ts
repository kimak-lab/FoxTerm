import { Browser, Clipboard, Events } from '@wailsio/runtime';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { SessionService } from '../../bindings/ai-cli-interactive';
import { Kind } from '../../bindings/ai-cli-interactive/internal/session';

interface Output {
	id: string;
	seq: number;
	data: string;
}

const theme = {
	background: '#0a0a0a',
	foreground: '#dfe1e7',
	cursor: '#e8a15c',
	cursorAccent: '#0a0a0a',
	selectionBackground: '#3b4252',
	black: '#2a2e37',
	red: '#ec7279',
	green: '#8fc67f',
	yellow: '#e3b868',
	blue: '#7aa7e9',
	magenta: '#c495df',
	cyan: '#6dc1c4',
	white: '#cfd2da',
	brightBlack: '#79808f',
	brightRed: '#f58f95',
	brightGreen: '#a8d99a',
	brightYellow: '#f1cc85',
	brightBlue: '#9bc0f5',
	brightMagenta: '#d7b0ee',
	brightCyan: '#8ed7da',
	brightWhite: '#f5f6f8'
};

const decode = (base64: string) => Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));

const openLink = (_: MouseEvent, url: string) => {
	if (/^https?:\/\//i.test(url)) void Browser.OpenURL(url);
};

/** Emulator di sisi Go sudah menjawab query terminal, jadi xterm.js tidak boleh ikut menjawab. */
function silenceReplies(term: Terminal) {
	const swallow = () => true;
	for (const id of [
		{ final: 'c' },
		{ prefix: '>', final: 'c' },
		{ prefix: '=', final: 'c' },
		{ prefix: '>', final: 'q' },
		{ final: 'n' },
		{ prefix: '?', final: 'n' },
		{ intermediates: '$', final: 'p' },
		{ prefix: '?', intermediates: '$', final: 'p' },
		{ prefix: '?', final: 'u' }
	]) {
		term.parser.registerCsiHandler(id, swallow);
	}
	term.parser.registerDcsHandler({ intermediates: '$', final: 'q' }, swallow);
	for (const id of [4, 10, 11, 12]) {
		term.parser.registerOscHandler(id, (data) => data.split(';').includes('?'));
	}
}

interface View {
	host: HTMLElement;
	focus: () => void;
	dispose: () => void;
}

const views = new Map<string, View>();
/** Terminal yang diminta menerima ketikan begitu siap. */
let requested: string | undefined;
/** Terminal yang terakhir menerima ketikan. */
let last: string | undefined;

/** Memindahkan ketikan ke satu terminal, begitu terminal itu siap. */
export function focusTerminal(id: string) {
	const view = views.get(id);
	requested = view ? undefined : id;
	view?.focus();
}

/** Fokus hilang saat elemennya dipindah. Dikembalikan hanya bila belum ada elemen lain yang memakainya. */
const lostFocus = (id: string) => last === id && document.activeElement === document.body;

/** Menampilkan satu terminal di dalam element. Mengembalikan fungsi untuk melepasnya. */
export function showTerminal(element: HTMLElement, id: string, kind: Kind) {
	let view = views.get(id);
	if (view) {
		element.append(view.host);
		if (lostFocus(id)) view.focus();
	} else {
		const host = document.createElement('div');
		host.className = 'h-full overflow-hidden';
		host.addEventListener('focusin', () => (last = id));
		element.append(host);
		view = createView(host, id, kind);
		views.set(id, view);
	}
	const shown = view;
	return () => {
		// Saat grid disusun ulang, terminal langsung terpasang di tempat barunya. Terminal baru
		// dilepas bila memang tidak tampil lagi.
		setTimeout(() => {
			if (shown.host.isConnected || views.get(id) !== shown) return;
			views.delete(id);
			shown.dispose();
		});
	};
}

function createView(host: HTMLElement, id: string, kind: Kind): View {
	const term = new Terminal({
		theme,
		fontFamily: '"JetBrains Mono", "Ubuntu Mono", "DejaVu Sans Mono", monospace',
		fontSize: 13,
		scrollback: 10_000,
		linkHandler: { activate: openLink }
	});
	const fit = new FitAddon();
	term.loadAddon(fit);
	term.loadAddon(new WebLinksAddon(openLink));
	silenceReplies(term);
	term.open(host);

	let closed = false;

	// Panggilan ke Go berjalan paralel, jadi ketikan dikirim satu per satu agar tidak tertukar.
	let typed = '';
	let sending = false;
	async function send(data: string) {
		typed += data;
		if (sending) return;
		sending = true;
		try {
			while (typed) {
				const batch = typed;
				typed = '';
				await SessionService.Input(id, batch);
			}
		} catch {
			typed = ''; // sesi sudah ditutup
		} finally {
			sending = false;
		}
	}

	term.attachCustomKeyEventHandler((e) => {
		const copy = e.ctrlKey && e.shiftKey && e.code === 'KeyC';
		const paste = e.ctrlKey && e.shiftKey && e.code === 'KeyV';
		const newline = kind === Kind.Claude && e.key === 'Enter' && e.shiftKey && !e.ctrlKey && !e.altKey;
		if (!copy && !paste && !newline) return true;
		e.preventDefault();
		if (e.type === 'keydown') {
			if (copy && term.hasSelection()) void Clipboard.SetText(term.getSelection());
			if (paste) void Clipboard.Text().then((text) => term.paste(text));
			if (newline) void send('\x1b\r'); // Alt+Enter: baris baru di Claude Code
		}
		return false;
	});

	// Output yang datang sebelum layar awal siap, atau tidak berurutan, ditahan dulu.
	const held = new Map<number, string>();
	let next: number | undefined;
	function flush() {
		if (next === undefined) return;
		for (let data = held.get(next); data !== undefined; data = held.get(next)) {
			held.delete(next++);
			term.write(decode(data));
		}
	}
	const off = Events.On('output', (e: { data: Output }) => {
		if (e.data.id !== id || (next !== undefined && e.data.seq < next)) return;
		held.set(e.data.seq, e.data.data);
		flush();
	});

	// Batas grid yang sedang ditarik mengubah ukuran terus-menerus, jadi program cukup diberi
	// tahu setelah berhenti sebentar.
	let resizing: ReturnType<typeof setTimeout> | undefined;
	const observer = new ResizeObserver(() => {
		clearTimeout(resizing);
		resizing = setTimeout(() => {
			if (host.clientWidth && host.clientHeight) fit.fit();
		}, 60);
	});

	void SessionService.Attach(id).then(
		(screen) => {
			if (closed) return;
			term.resize(screen.cols, screen.rows);
			term.write(screen.data, () => {
				if (closed) return;
				term.onData((data) => void send(data));
				term.onBinary((data) => void send(data));
				term.onResize(({ cols, rows }) => void SessionService.Resize(id, cols, rows).catch(() => {}));
				observer.observe(host);
				if (requested === id || lostFocus(id)) term.focus();
				if (requested === id) requested = undefined;
			});
			for (const seq of held.keys()) if (seq <= screen.seq) held.delete(seq);
			next = screen.seq + 1;
			flush();
		},
		() => {} // sesi ditutup sebelum sempat tampil
	);

	return {
		host,
		focus: () => term.focus(),
		dispose() {
			closed = true;
			off();
			clearTimeout(resizing);
			observer.disconnect();
			term.dispose();
			void SessionService.Detach(id);
		}
	};
}
