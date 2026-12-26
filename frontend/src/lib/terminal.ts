import { Browser, Clipboard, Events, System } from '@wailsio/runtime';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import { Terminal, type ITerminalOptions, type ITheme } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { untrack } from 'svelte';
import { SessionService } from '../../bindings/foxterm';
import { Kind } from '../../bindings/foxterm/internal/session';
import { controls } from '#lib/control.svelte.ts';
import { sendsAltBackspace, sendsQueued } from '#lib/keys.ts';
import { loopbackLink, type LoopbackLink } from '#lib/links.ts';
import { filesPanel } from '#lib/files.svelte.ts';
import { linesUp, scrollLine } from '#lib/follow.ts';
import { pathLinks, type PathTarget } from '#lib/paths.ts';
import { Connection, projects } from '#lib/projects.svelte.ts';
import { settings } from '#lib/settings.svelte.ts';
import { TypingQueue } from '#lib/typing.ts';
import { OutputOrder, type Output } from '#lib/updates.ts';

// The background and foreground must match the ones in internal/session/terminal.go.
export const darkTheme: ITheme = {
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

export const lightTheme: ITheme = {
	background: '#ffffff',
	foreground: '#24292f',
	cursor: '#b45309',
	cursorAccent: '#ffffff',
	selectionBackground: '#b6d7ff',
	black: '#24292f',
	red: '#cf222e',
	green: '#116329',
	yellow: '#7d4e00',
	blue: '#0969da',
	magenta: '#8250df',
	cyan: '#1b7c83',
	white: '#6e7781',
	brightBlack: '#57606a',
	brightRed: '#a40e26',
	brightGreen: '#1a7f37',
	brightYellow: '#633c01',
	brightBlue: '#0550ae',
	brightMagenta: '#6639ba',
	brightCyan: '#3192aa',
	brightWhite: '#8c959f'
};

/** The CSS font list for a font from the settings. */
export const fontFamily = (font: string) =>
	`${font ? `"${font}", ` : ''}"JetBrains Mono", "Ubuntu Mono", "DejaVu Sans Mono", Menlo, "Cascadia Mono", Consolas, monospace`;

function look(): ITerminalOptions {
	const { font, fontSize, scrollback } = settings.current;
	return {
		theme: settings.dark ? darkTheme : lightTheme,
		// Programs that expect a dark background can print colors that are unreadable on a light one.
		minimumContrastRatio: settings.dark ? 1 : 4.5,
		fontFamily: fontFamily(font),
		fontSize,
		scrollback
	};
}

/** Applies the settings to the terminals on screen. */
export function restyleTerminals() {
	const options = look();
	for (const view of views.values()) view.restyle(options);
}

/** Whether a terminal is on another computer. */
const isRemote = (id: string) => id.includes(':');

const decode = (base64: string) => Uint8Array.from(atob(base64), (c) => c.charCodeAt(0));

/** Opens a link to a port of the computer that a terminal is on, which is not this one. */
let openPort: (terminalId: string, link: LoopbackLink) => void = () => {};

export function setPortOpener(open: typeof openPort) {
	openPort = open;
}

/** Told whether a terminal has text selected, when that changes. */
let onSelected: (id: string, selected: boolean) => void = () => {};

export function setSelectionListener(fn: typeof onSelected) {
	onSelected = fn;
}

/** The text that is selected in a terminal, or "". */
export const selectedText = (id: string) => views.get(id)?.selection() ?? '';

/** Opens a link that was clicked in a terminal, or in what is written about it. */
export const openLink = (id: string) => (_: MouseEvent, url: string) => {
	if (!/^https?:\/\//i.test(url)) return;
	const link = isRemote(id) ? loopbackLink(url) : undefined;
	if (link) openPort(id, link);
	else void Browser.OpenURL(url);
};

/** Links paths in a terminal to the files of its project. */
function fileLinks(term: Terminal, id: string) {
	const project = () => projects.list.find((p) => p.terminals?.some((t) => t.id === id));
	return pathLinks(term, {
		context() {
			const found = project();
			const computer = found && projects.computerOf(found.id);
			// Nothing is asked of a computer that is not connected.
			if (!found || (computer && computer.status !== Connection.Online)) return;
			const cwd = found.terminals?.find((t) => t.id === id)?.cwd;
			// The paths are those of the computer that runs the program.
			const windows = computer ? computer.os === 'windows' : System.IsWindows();
			return { projectId: found.id, project: found.path, cwd: cwd || found.path, windows };
		},
		exists: async (projectId, paths) => (await SessionService.FilesExist(projectId, paths)) ?? [],
		open(projectId, { path, line, column }: PathTarget) {
			const found = project();
			if (found?.id !== projectId) return;
			const files = filesPanel.of(found);
			files.open = true;
			files.openAt(path, line, column);
		}
	});
}

/** The emulator on the Go side already answers terminal queries, so xterm.js must not answer too. */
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

/** How many pixels at the bottom of a terminal something lies over, such as its shared draft. */
const covers = new Map<string, number>();

/** Keeps the cursor of a terminal in view above what lies over it. The terminal keeps its size. */
export function coverTerminal(id: string, pixels: number) {
	if (pixels > 0) covers.set(id, pixels);
	else covers.delete(id);
	views.get(id)?.lift();
}

interface View {
	host: HTMLElement;
	/** Moves the terminal up as far as what lies over it needs. */
	lift: () => void;
	focus: () => void;
	selection: () => string;
	restyle: (options: ITerminalOptions) => void;
	/** Fits the terminal to its tile. */
	refit: () => void;
	/** Scrolls to where the followed one is. */
	place: () => void;
	takeControl: () => Promise<unknown>;
	askControl: () => Promise<unknown>;
	answerControl: (request: string, give: boolean) => Promise<unknown>;
	dispose: () => void;
}

const views = new Map<string, View>();
/** The terminals whose size another viewer decides on. */
const controlled = new Set<string>();

/**
 * Set while this window follows someone. It then sends no size, so a terminal keeps the size that it has, and no
 * terminal takes the focus by itself.
 */
let watching = false;
/** The followed terminal, and how many lines it is scrolled up. */
let wanted: { id: string; lines: number } | undefined;
/** Told how far a terminal is scrolled up from its bottom, in lines, when that changes. */
let onScrolled: (id: string, lines: number) => void = () => {};

export function setScrollListener(fn: typeof onScrolled) {
	onScrolled = fn;
}

export function setWatching(value: boolean) {
	watching = value;
	wanted = undefined;
	if (value) last = requested = undefined;
	for (const [id, view] of views) {
		scrollable(view.host, value || controlled.has(id));
		if (!value) view.refit();
	}
}

/** Scrolls a followed terminal, now or once it is shown. */
export function scrollTerminal(id: string, lines: number) {
	wanted = { id, lines };
	views.get(id)?.place();
}

/** A terminal with a size from elsewhere can be larger than its tile. */
function scrollable(host: HTMLElement, value: boolean) {
	host.style.overflow = value ? 'auto' : 'hidden';
}

/** Tells whether another viewer decides on the size of a terminal. */
export function setControlled(id: string, value: boolean) {
	if (value) controlled.add(id);
	else if (controlled.delete(id)) views.get(id)?.refit();
	const view = views.get(id);
	if (view) scrollable(view.host, watching || value);
}

/** Lets this window decide on the size of a terminal, which also gives it control of the typing. */
export async function takeControl(id: string) {
	await views.get(id)?.takeControl();
}

/** Asks who has control of a terminal to give it to this window. */
export async function askControl(id: string) {
	await views.get(id)?.askControl();
}

/** Gives control to who has asked for it, or keeps it. request is the one that was shown. */
export async function answerControl(id: string, request: string, give: boolean) {
	await views.get(id)?.answerControl(request, give);
}

/** The IDs of the questions of agents that are shown with the terminals. */
const questions = new Map<string, string>();

/** Tells which question is shown with a terminal, "" for none. Enter in the terminal answers it. */
export function setQuestion(id: string, confirmId: string) {
	if (confirmId) questions.set(id, confirmId);
	else questions.delete(id);
}

/** The terminal that should receive typing as soon as it is ready. */
let requested: string | undefined;
/** The terminal that last received typing. */
let last: string | undefined;

/** Makes the terminals reachable, if something of the page covers them. */
let uncover = () => {};

export function setUncover(fn: typeof uncover) {
	uncover = fn;
}

/** Moves typing to a terminal, as soon as that terminal is ready. */
export function focusTerminal(id: string) {
	uncover();
	const view = views.get(id);
	requested = view ? undefined : id;
	view?.focus();
}

/** Focus is lost when its element moves. It is only restored if no other element has taken it. */
const lostFocus = (id: string) => last === id && document.activeElement === document.body;

/** Shows a terminal inside element. Returns a function that detaches it. */
export function showTerminal(element: HTMLElement, id: string, kind: Kind) {
	let view = views.get(id);
	if (view) {
		element.append(view.host);
		if (!watching && lostFocus(id)) view.focus();
	} else {
		const host = document.createElement('div');
		host.className = 'h-full';
		host.addEventListener('focusin', () => (last = id));
		element.append(host);
		view = createView(host, id, kind);
		views.set(id, view);
		scrollable(host, watching || controlled.has(id));
	}
	const shown = view;
	return () => {
		// When the grid is rearranged, the terminal is mounted in its new place right away. It is
		// only disposed of if it is really no longer shown.
		setTimeout(() => {
			if (shown.host.isConnected || views.get(id) !== shown) return;
			views.delete(id);
			shown.dispose();
		});
	};
}

function createView(host: HTMLElement, id: string, kind: Kind): View {
	const term = new Terminal({
		// A change of settings must not remount the terminal.
		...untrack(look),
		linkHandler: { activate: openLink(id) }
	});
	const fit = new FitAddon();
	term.onSelectionChange(() => onSelected(id, term.hasSelection()));
	term.loadAddon(fit);
	term.loadAddon(new WebLinksAddon(openLink(id)));
	// After the one for addresses, which comes first where the two overlap.
	term.registerLinkProvider(fileLinks(term, id));
	silenceReplies(term);
	term.open(host);

	const onWindows = () => (isRemote(id) ? projects.computerOf(id)?.os === 'windows' : System.IsWindows());
	let closed = false;

	const queue = new TypingQueue((data, confirmId) => SessionService.Input(id, viewer ?? '', data, confirmId));
	const send = (data: string) => queue.type(data, questions.get(id) ?? '');

	term.attachCustomKeyEventHandler((e) => {
		const copy = e.ctrlKey && e.shiftKey && e.code === 'KeyC';
		const paste = e.ctrlKey && e.shiftKey && e.code === 'KeyV';
		const newline = kind !== Kind.Shell && e.key === 'Enter' && e.shiftKey && !e.ctrlKey && !e.altKey;
		const deleteWord = sendsAltBackspace(e, kind === Kind.Shell, onWindows());
		const sendQueued = sendsQueued(e, kind === Kind.Claude);
		if (!copy && !paste && !newline && !deleteWord && !sendQueued) return true;
		e.preventDefault();
		if (e.type === 'keydown') {
			if (copy && term.hasSelection()) void Clipboard.SetText(term.getSelection());
			if (paste) void Clipboard.Text().then((text) => term.paste(text));
			if (newline) void send('\x1b\r'); // Alt+Enter: a new line in Claude Code and Codex
			if (deleteWord) void send('\x1b\x7f'); // Alt+Backspace
			if (sendQueued) void send('\x18\x13'); // Ctrl+X Ctrl+S, see sendNow in Go
		}
		return false;
	});

	let viewer: string | undefined;
	/** The size of the program, which the output is meant for. */
	let size = { cols: 0, rows: 0 };
	let following = false;
	function follow() {
		following = true;
		term.resize(size.cols, size.rows);
		following = false;
	}
	const order = new OutputOrder(({ data, size: next, reset }) => {
		if (!next) return term.write(decode(data));
		// Output that was written before must still be drawn with the old size.
		term.write(reset ? '\x1bc' : '', () => {
			size = next;
			if (closed || (next.by === viewer && !reset)) return;
			follow();
			refit(); // unless the other viewer still has control
		});
	});
	const off = Events.On('output', (e: { data: Output }) => {
		if (e.data.id === id) order.receive(e.data);
	});

	// Dragging a grid divider changes the size continuously, so the program is only told once
	// it has paused for a moment.
	let resizing: ReturnType<typeof setTimeout> | undefined;
	const refit = () => {
		clearTimeout(resizing);
		resizing = setTimeout(() => {
			if (!host.clientWidth || !host.clientHeight) return;
			if (!controlled.has(id) && !watching) fit.fit();
			else showCursor();
			lift();
		}, 60);
	};
	function lift() {
		const covered = covers.get(id) ?? 0;
		let shift = 0;
		// Not while the user looks at what is higher up.
		if (covered && term.buffer.active.viewportY >= term.buffer.active.baseY) {
			const row = (host.querySelector<HTMLElement>('.xterm-screen')?.clientHeight ?? 0) / term.rows;
			const bottom = (term.buffer.active.cursorY + 2) * row - host.scrollTop;
			shift = Math.max(0, Math.min(covered, bottom - (host.clientHeight - covered)));
		}
		host.style.transform = shift ? `translateY(${-shift}px)` : '';
	}
	/** What is said about control takes room below a terminal whose size is from elsewhere. Its last lines,
	 * with what is typed and asked there, stay in view. */
	function showCursor() {
		if (!watching && (!controlled.has(id) || (!controls.of(id) && !controls.news(id)))) return;
		const row = host.scrollHeight / term.rows;
		const bottom = Math.min(host.scrollHeight, (term.buffer.active.cursorY + 2) * row);
		// Higher up, the followed one sees the line at the top, so that one has to be in view.
		if (watching && linesUp(term.buffer.active.baseY, term.buffer.active.viewportY)) host.scrollTop = 0;
		else if (bottom > host.scrollTop + host.clientHeight) host.scrollTop = bottom - host.clientHeight;
	}
	let placing = 0;
	let settling: ReturnType<typeof setTimeout> | undefined;
	function place() {
		if (!ready || wanted?.id !== id) return;
		cancelAnimationFrame(placing);
		// In the next frame, because xterm only then knows how far it can scroll after new output.
		placing = requestAnimationFrame(() => {
			if (closed || wanted?.id !== id) return;
			term.scrollToLine(scrollLine(term.buffer.active.baseY, wanted.lines));
			showCursor();
		});
	}
	let scrolled = 0;
	function tellScrolled() {
		const lines = linesUp(term.buffer.active.baseY, term.buffer.active.viewportY);
		if (lines !== scrolled) onScrolled(id, (scrolled = lines));
	}
	async function resize(cols: number, rows: number) {
		if (following || watching || !viewer) return;
		try {
			// Another viewer may have taken control just now.
			if (!(await SessionService.Resize(id, viewer, cols, rows)) && !closed) follow();
		} catch {
			// the session is already closed
		}
	}
	const observer = new ResizeObserver(refit);
	term.onScroll(() => {
		tellScrolled();
		lift();
	});
	term.onWriteParsed(() => {
		tellScrolled();
		lift();
		// Higher up, the output can be behind what the followed one has said. Once it has paused, because until then
		// the position that was said can be the older of the two.
		if (wanted?.id === id && wanted.lines) {
			clearTimeout(settling);
			settling = setTimeout(place, 200);
		} else {
			showCursor();
		}
	});
	let ready = false;

	let attaching: ReturnType<typeof setTimeout> | undefined;
	const attach = () => void SessionService.Attach(id).then(
		(screen) => {
			viewer = screen.viewer;
			if (closed) return void SessionService.Detach(viewer);
			size = { cols: screen.cols, rows: screen.rows };
			follow();
			term.write(decode(screen.data ?? ''), () => {
				if (closed) return;
				term.onData((data) => void send(data));
				term.onBinary((data) => void send(data));
				term.onResize(({ cols, rows }) => void resize(cols, rows));
				observer.observe(host);
				ready = true;
				place();
				if (!watching && (requested === id || lostFocus(id))) term.focus();
				if (requested === id) requested = undefined;
			});
			order.start(viewer, screen.seq);
		},
		() => {
			// Either the session was closed before it could be shown, or there is no connection to its
			// computer. Then it is shown once there is one.
			if (!closed && isRemote(id)) attaching = setTimeout(attach, 1000);
		}
	);
	attach();

	return {
		host,
		lift,
		focus: () => term.focus(),
		selection: () => term.getSelection(),
		restyle(options) {
			term.options = options;
			if (ready) refit(); // the size of a character may have changed
		},
		refit: () => {
			if (ready) refit();
		},
		place,
		takeControl: async () => viewer && SessionService.TakeControl(id, viewer),
		askControl: async () => viewer && SessionService.AskControl(id, viewer),
		answerControl: async (request, give) => viewer && SessionService.AnswerControl(id, viewer, request, give),
		dispose() {
			closed = true;
			off();
			clearTimeout(attaching);
			clearTimeout(resizing);
			cancelAnimationFrame(placing);
			clearTimeout(settling);
			observer.disconnect();
			term.dispose();
			onSelected(id, false);
			if (scrolled) onScrolled(id, 0);
			if (viewer) void SessionService.Detach(viewer);
		}
	};
}
