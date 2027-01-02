/**
 * The CodeMirror setups of the file viewer and of the shared draft. It is large, so it is only imported once
 * a file or a draft is opened.
 */
import { history, historyKeymap, standardKeymap } from '@codemirror/commands';
import { bracketMatching, HighlightStyle, syntaxHighlighting } from '@codemirror/language';
import { closeLintPanel, lintKeymap, openLintPanel, previousDiagnostic, setDiagnostics } from '@codemirror/lint';
import { highlightSelectionMatches, openSearchPanel, search, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState, StateEffect, StateField, Text, Transaction } from '@codemirror/state';
import {
	closeHoverTooltips,
	Decoration,
	drawSelection,
	EditorView,
	hasHoverTooltips,
	highlightSpecialChars,
	hoverTooltip,
	keymap,
	lineNumbers,
	placeholder,
	showTooltip,
	ViewPlugin,
	WidgetType,
	type Command,
	type DecorationSet,
	type Tooltip
} from '@codemirror/view';
import { tags } from '@lezer/highlight';
import type { ITheme } from '@xterm/xterm';
import { languageFor } from '#lib/infra/languages.ts';
import { appendText, positionOf, rangeOf, severityOf, type Position, type Problem } from '#lib/domain/lsp.ts';
import { visibleName } from '#lib/domain/names.ts';
import { peers, type DraftCursor } from '#lib/infra/shared-draft.ts';
import { darkTheme, lightTheme } from '#lib/infra/themes.ts';
import { canColor, codePoint, HIDDEN_CHARS, keptLine, lineHunks, textChanges, textLines } from '#lib/domain/viewer.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** The colors of the code are those of the terminals. */
const colors = (theme: ITheme) => ({
	'--code-comment': theme.brightBlack!,
	'--code-keyword': theme.magenta!,
	'--code-string': theme.green!,
	'--code-number': theme.yellow!,
	'--code-name': theme.blue!,
	'--code-type': theme.cyan!,
	'--code-property': theme.red!,
	'--code-selection': theme.selectionBackground!,
	'--code-cursor': theme.cursor!
});

const highlight = HighlightStyle.define([
	{ tag: [tags.comment, tags.meta], color: 'var(--code-comment)' },
	{ tag: [tags.keyword, tags.self], color: 'var(--code-keyword)' },
	{ tag: [tags.string, tags.special(tags.string), tags.regexp, tags.attributeValue, tags.inserted], color: 'var(--code-string)' },
	{ tag: [tags.number, tags.bool, tags.atom, tags.color, tags.constant(tags.variableName)], color: 'var(--code-number)' },
	{ tag: [tags.function(tags.variableName), tags.function(tags.propertyName), tags.labelName], color: 'var(--code-name)' },
	{ tag: [tags.typeName, tags.className, tags.namespace, tags.tagName], color: 'var(--code-type)' },
	{ tag: [tags.propertyName, tags.attributeName, tags.deleted, tags.invalid], color: 'var(--code-property)' },
	{ tag: tags.heading, color: 'var(--code-name)', fontWeight: 'bold' },
	{ tag: tags.strong, fontWeight: 'bold' },
	{ tag: tags.emphasis, fontStyle: 'italic' },
	{ tag: tags.link, textDecoration: 'underline' },
	{ tag: tags.strikethrough, textDecoration: 'line-through' }
]);

// The "dark" class of the page switches the colors, so the editor needs no change when the theme does.
// The font and its size come from the element around the editor.
const look = EditorView.theme({
	'&': { ...colors(lightTheme), height: '100%', color: 'var(--foreground)', backgroundColor: 'var(--background)' },
	'.dark &': colors(darkTheme),
	'&.cm-focused': { outline: '1px solid var(--ring)', outlineOffset: '-1px' },
	'.cm-scroller': { fontFamily: 'inherit', lineHeight: '1.5' },
	'.cm-content': { caretColor: 'var(--code-cursor)' },
	'.cm-cursor': { borderLeftColor: 'var(--code-cursor)', borderLeftWidth: '2px' },
	'&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionLayer .cm-selectionBackground': {
		backgroundColor: 'var(--code-selection)'
	},
	'.cm-target': { backgroundColor: 'rgb(234 179 8 / 0.18)' },
	'.cm-gutters': { backgroundColor: 'var(--background)', color: 'var(--muted-foreground)', border: 'none' },
	'.cm-specialChar': {
		margin: '0 1px',
		padding: '0 2px',
		borderRadius: '3px',
		fontSize: '0.85em',
		color: '#b45309',
		backgroundColor: 'rgb(245 158 11 / 0.2)'
	},
	'.dark & .cm-specialChar': { color: '#fcd34d' },
	'.cm-selectionMatch': { backgroundColor: 'rgb(128 128 128 / 0.25)' },
	'.cm-searchMatch': { backgroundColor: 'rgb(234 179 8 / 0.3)', outline: 'none' },
	'.cm-searchMatch-selected': { backgroundColor: 'rgb(234 179 8 / 0.55)' },
	// The search is part of the app, not of the file, so it has the font of the app.
	'.cm-panels': { backgroundColor: 'var(--card)', color: 'var(--foreground)', fontFamily: "'Geist Variable', sans-serif", fontSize: '12px' },
	'.cm-panel.cm-search label': { fontSize: 'inherit' },
	'.cm-panels.cm-panels-top': { borderBottom: '1px solid var(--border)' },
	'.cm-textfield': { backgroundColor: 'var(--background)', border: '1px solid var(--input)', borderRadius: '4px' },
	'.cm-button': { backgroundImage: 'none', backgroundColor: 'var(--muted)', border: '1px solid var(--border)', borderRadius: '4px' },
	'.cm-button:active': { backgroundImage: 'none' },
	// What a language server says. It is text from the files of the project.
	'.cm-tooltip': {
		backgroundColor: 'var(--popover)',
		color: 'var(--popover-foreground)',
		border: '1px solid var(--border)',
		borderRadius: '6px'
	},
	'.cm-tooltip-hover .cm-tooltip-section:not(:first-child)': { borderTop: '1px solid var(--border)' },
	'.cm-info': {
		maxWidth: 'min(40rem, 80vw)',
		maxHeight: '40vh',
		overflow: 'auto',
		padding: '4px 8px',
		whiteSpace: 'pre-wrap',
		overflowWrap: 'anywhere',
		unicodeBidi: 'isolate'
	},
	'.cm-tooltip-lint': { maxWidth: 'min(40rem, 80vw)', maxHeight: '40vh', overflow: 'auto', overflowWrap: 'anywhere' },
	'.cm-panels.cm-panels-bottom': { borderTop: '1px solid var(--border)' },
	'.cm-panel.cm-panel-lint ul [aria-selected], .cm-panel.cm-panel-lint ul:focus [aria-selected]': {
		backgroundColor: 'var(--accent)',
		color: 'var(--accent-foreground)'
	},
	'.cm-panel.cm-panel-lint button[name=close]': { color: 'var(--foreground)' }
});

/** A character that cannot be seen is shown as its number. */
function mark(code: number) {
	const span = document.createElement('span');
	const description = t('Hidden character {code}', { code: codePoint(code) });
	span.textContent = codePoint(code);
	span.className = 'cm-specialChar';
	span.title = description;
	span.setAttribute('role', 'img');
	span.setAttribute('aria-label', description);
	return span;
}

/** Marks the line that starts at a position, until the cursor is moved. */
const setTarget = StateEffect.define<number>();
const targetLine = StateField.define<DecorationSet>({
	create: () => Decoration.none,
	update(marks, transaction) {
		for (const effect of transaction.effects) {
			if (effect.is(setTarget)) return Decoration.set(Decoration.line({ class: 'cm-target' }).range(effect.value));
		}
		return transaction.selection ? Decoration.none : marks.map(transaction.changes);
	},
	provide: (field) => EditorView.decorations.from(field)
});

/** A text from a server, in a box over the file. */
function infoBox(text: string) {
	const dom = document.createElement('div');
	dom.className = 'cm-info';
	dom.dir = 'ltr';
	dom.tabIndex = 0;
	dom.setAttribute('role', 'status');
	appendText(dom, text, mark);
	return dom;
}

/** Shows a box at a place that was asked about with the keyboard, or takes it away. */
const setInfo = StateEffect.define<Tooltip | null>();
const info = StateField.define<Tooltip | null>({
	create: () => null,
	update(tooltip, transaction) {
		for (const effect of transaction.effects) if (effect.is(setInfo)) return effect.value;
		return transaction.docChanged || transaction.selection ? null : tooltip;
	},
	provide: (field) => showTooltip.from(field)
});

/** What the viewer asks of language support, if the file can have it. */
export interface LanguageHooks {
	/** Whether the user has turned it on for this file. */
	enabled(): boolean;
	/** What there is to say about a place, or "". byKey means that the user has asked for it. */
	hover(at: Position, byKey: boolean): Promise<string>;
	definition(at: Position): void;
	/** Gives up on what is awaited, or closes an answer. Returns false if there is none. */
	dismiss(): boolean;
}

const onMac = () => navigator.userAgent.includes('Mac');

/** The mouse, the keys, and the boxes of language support. */
function languageSupport(hooks: LanguageHooks) {
	/** Asks about the place of the cursor, and shows the answer there. */
	const describe: Command = (view) => {
		if (!hooks.enabled()) return false;
		const { doc, selection } = view.state;
		const pos = selection.main.head;
		void hooks.hover(positionOf(doc, pos), true).then((text) => {
			// Not if the cursor has moved on, or the file has changed.
			if (!text || view.state.doc !== doc || !view.state.selection.eq(selection) || !view.dom.isConnected) return;
			const create = () => {
				const dom = infoBox(text);
				// Not to the panel around the editor, which Escape closes.
				dom.addEventListener('keydown', (e) => {
					if (e.key !== 'Escape') return;
					e.preventDefault();
					view.focus();
					view.dispatch({ effects: setInfo.of(null) });
				});
				return { dom };
			};
			view.dispatch({ effects: setInfo.of({ pos, above: true, create }) });
		});
		return true;
	};
	const define: Command = (view) => {
		if (!hooks.enabled()) return false;
		hooks.definition(positionOf(view.state.doc, view.state.selection.main.head));
		return true;
	};
	const close: Command = (view) => {
		let closed = hooks.dismiss();
		if (view.state.field(info)) {
			view.dispatch({ effects: setInfo.of(null) });
			closed = true;
		}
		if (hasHoverTooltips(view.state)) {
			view.dispatch({ effects: closeHoverTooltips });
			closed = true;
		}
		return closed;
	};
	const extension = [
		info,
		hoverTooltip(
			async (view, pos) => {
				const word = view.state.wordAt(pos);
				if (!word || !hooks.enabled()) return null;
				const { doc } = view.state;
				const text = await hooks.hover(positionOf(doc, pos), false);
				if (!text || view.state.doc !== doc) return null;
				return { pos: word.from, end: word.to, above: true, create: () => ({ dom: infoBox(text) }) };
			},
			{ hideOnChange: true }
		),
		keymap.of([
			{ key: 'F12', run: define, preventDefault: true },
			{ key: 'Mod-i', run: describe },
			{ key: 'Shift-F8', run: previousDiagnostic },
			...lintKeymap,
			{ key: 'Escape', run: close },
			{ key: 'Escape', run: closeLintPanel }
		]),
		// As in other editors, a click with Ctrl, or Command on a Mac, goes to the definition.
		EditorView.domEventHandlers({
			mousedown(e, view) {
				if (e.button !== 0 || e.shiftKey || !(onMac() ? e.metaKey : e.ctrlKey) || !hooks.enabled()) return false;
				const pos = view.posAtCoords({ x: e.clientX, y: e.clientY });
				if (pos === null) return false;
				e.preventDefault();
				view.focus();
				view.dispatch({ selection: { anchor: pos } });
				hooks.definition(positionOf(view.state.doc, pos));
				return true;
			}
		})
	];
	return { extension, describe };
}

/** The words of the search and of the list of errors, which CodeMirror has in English. */
const phrases = () => ({
	Find: t('Find'),
	next: t('next|match'),
	previous: t('previous|match'),
	all: t('all|match'),
	'match case': t('match case'),
	regexp: t('regexp'),
	'by word': t('by word'),
	close: t('close|panel'),
	'current match': t('current match'),
	'on line': t('on line'),
	'Go to line': t('Go to line'),
	go: t('go|line'),
	Diagnostics: t('Diagnostics'),
	'No diagnostics': t('No diagnostics')
});

export interface Viewer {
	view: EditorView;
	/** Takes in another text of the same file. What is seen, selected, and searched for stays. */
	update(text: string): void;
	/** Takes the keyboard, and goes to a line and column, both counted from 1, if a line is given. */
	jump(line?: number, column?: number): void;
	/** Opens the search of the file, or goes back to it. */
	search(): void;
	/** Underlines the errors and warnings, in the place of the ones from before. */
	problems(list: readonly Problem[]): void;
	/** Opens the list of errors and warnings, or goes back to it. */
	showProblems(): void;
	/** The place of the cursor. */
	cursor(): Position;
	/** The place that the user looks at: that of the cursor, or the first line in view if the cursor is not there. */
	place(): Position;
	/** Shows what there is to say about the place of the cursor. */
	describe(): void;
	destroy(): void;
}

export interface ViewerOptions {
	/** The path of the file in the project, which also tells its language. */
	path: string;
	text: string;
	/** Where to scroll to, from an earlier call of onscroll for the same text. */
	scroll?: StateEffect<unknown>;
	onscroll?: (scroll: StateEffect<unknown>) => void;
	language?: LanguageHooks;
}

/** Shows a text inside parent, where nothing that the user does can change it. */
export function createViewer(parent: HTMLElement, { path, text, scroll, onscroll, language: hooks }: ViewerOptions): Viewer {
	const language = new Compartment();
	const lines = textLines(text);
	/** The line to keep where it is once the new text has been measured, and how far down it was. */
	let keep: { pos: number; offset: number } | undefined;
	/**
	 * The line that was put in its place last, and the scroll position that this gave. The browser
	 * rounds that position, so measuring it again would move the text a little with every new one.
	 */
	let put: { pos: number; offset: number; scrollTop: number } | undefined;
	const support = hooks && languageSupport(hooks);
	const view: EditorView = new EditorView({
		parent,
		scrollTo: scroll,
		state: EditorState.create({
			doc: Text.of(lines),
			extensions: [
				// Not editable at all, so that nothing typed, pasted, or dropped reaches the page. The
				// keyboard still moves through the text, with a cursor that the editor draws.
				EditorState.readOnly.of(true),
				EditorView.editable.of(false),
				EditorView.contentAttributes.of({ tabindex: '0', 'aria-label': t('Content of {path}', { path: visibleName(path) }) }),
				EditorState.phrases.of(phrases()),
				lineNumbers(),
				highlightSpecialChars({ specialChars: HIDDEN_CHARS, render: mark }),
				drawSelection(),
				bracketMatching(),
				search({ top: true }),
				highlightSelectionMatches(),
				// Before the other keys, so that Escape first closes what is over the text.
				support?.extension ?? [],
				keymap.of([...searchKeymap, ...standardKeymap]),
				syntaxHighlighting(highlight),
				language.of([]),
				targetLine,
				look,
				// The editor keeps its place by itself, but shows lines that were added right above it,
				// and goes to the end if all of a short text could be seen.
				EditorView.scrollHandler.of((view, range) => {
					if (!keep || range.head !== keep.pos) return false;
					view.scrollDOM.scrollTop = view.lineBlockAt(keep.pos).top - keep.offset;
					put = { ...keep, scrollTop: view.scrollDOM.scrollTop };
					keep = undefined;
					scrolled();
					return true;
				})
			]
		})
	});

	let destroyed = false;
	let colored = false;
	// Until the language is there, and if it cannot be loaded, the file is shown without colors.
	function color(wanted: boolean) {
		if (wanted === colored) return;
		colored = wanted;
		if (!wanted) return;
		languageFor(path)
			?.load()
			.then((support) => {
				if (!destroyed && colored) view.dispatch({ effects: language.reconfigure(support) });
			})
			.catch(() => {});
	}
	color(canColor(lines));

	const scrolled = () => onscroll?.(view.scrollSnapshot());
	view.scrollDOM.addEventListener('scroll', scrolled, { passive: true });

	/** The first line in view that stays as it is, or else the first one in view. */
	function anchor(before: string[], hunks: ReturnType<typeof lineHunks>) {
		const { doc } = view.state;
		const { scrollTop, clientHeight } = view.scrollDOM;
		// Where the view is meant to be: where a line that still waits puts it, or else the last one
		// that was put, if nothing has scrolled since.
		const held = keep ?? (put?.scrollTop === scrollTop ? put : undefined);
		const top = held ? view.lineBlockAt(held.pos).top - held.offset : scrollTop;
		const first = doc.lineAt(view.lineBlockAtHeight(top).from).number - 1;
		let line = first;
		for (let i = first; i < before.length && view.lineBlockAt(doc.line(i + 1).from).top < top + clientHeight; i++) {
			if (keptLine(hunks, i) === undefined) continue;
			line = i;
			break;
		}
		const offset = view.lineBlockAt(doc.line(line + 1).from).top - top;
		const changed = hunks.find((h) => line >= h.fromA && line < h.toA);
		const moved = keptLine(hunks, line) ?? changed!.fromB + Math.min(line - changed!.fromA, Math.max(changed!.toB - changed!.fromB - 1, 0));
		return { line: moved, offset };
	}

	function update(next: string) {
		const before = view.state.doc.toJSON();
		const after = textLines(next);
		const hunks = lineHunks(before, after);
		if (!hunks.length) return;
		const { line, offset } = anchor(before, hunks);
		// Text, not a string, in which a lone carriage return would end a line.
		const changes = view.state.changes(
			textChanges(before, after, hunks).map((c) => ({ ...c, insert: Text.of(c.insert.split('\n')) }))
		);
		const doc = changes.apply(view.state.doc);
		keep = { pos: doc.line(Math.min(line + 1, doc.lines)).from, offset };
		const colorable = canColor(after);
		view.dispatch({
			changes,
			// Colors are taken away before a very long line is there to be colored.
			effects: [
				EditorView.scrollIntoView(keep.pos, { y: 'start' }),
				...(colorable ? [] : [language.reconfigure([])])
			]
		});
		color(colorable);
	}

	function jump(number?: number, column?: number) {
		view.contentDOM.focus({ preventScroll: true });
		if (number === undefined) return;
		// The file can have become shorter since the place was printed.
		const line = view.state.doc.line(Math.min(Math.max(number, 1), view.state.doc.lines));
		const pos = Math.min(line.from + Math.max((column ?? 1) - 1, 0), line.to);
		keep = put = undefined;
		view.dispatch({
			selection: { anchor: pos },
			effects: [setTarget.of(line.from), EditorView.scrollIntoView(pos, { y: 'center' })]
		});
	}

	const cursor = () => positionOf(view.state.doc, view.state.selection.main.head);

	function place() {
		const { scrollTop, clientHeight } = view.scrollDOM;
		const line = view.lineBlockAt(view.state.selection.main.head);
		if (line.bottom > scrollTop && line.top < scrollTop + clientHeight) return cursor();
		return positionOf(view.state.doc, view.lineBlockAtHeight(scrollTop).from);
	}

	return {
		view,
		update,
		jump,
		search() {
			openSearchPanel(view);
		},
		problems(list) {
			view.dispatch(
				setDiagnostics(
					view.state,
					list.map((problem) => ({
						...rangeOf(view.state.doc, problem),
						severity: severityOf(problem.severity),
						message: problem.message,
						// Both are put on screen as text, also the message here, with its marks.
						source: problem.source ? visibleName(problem.source) : undefined,
						renderMessage: () => {
							const node = document.createElement('span');
							appendText(node, problem.message, mark);
							return node;
						}
					}))
				)
			);
		},
		showProblems() {
			openLintPanel(view);
		},
		cursor,
		place,
		describe() {
			view.focus();
			support?.describe(view);
		},
		destroy() {
			destroyed = true;
			view.scrollDOM.removeEventListener('scroll', scrolled);
			view.destroy();
		}
	};
}

/** How another writer of a shared draft looks: the name, and the color classes of their badge. */
export interface PeerLook {
	name: string;
	color: string;
	selection: string;
}

/** The cursor of another writer, with their name over it. */
class Caret extends WidgetType {
	constructor(
		readonly name: string,
		readonly color: string
	) {
		super();
	}

	eq(other: Caret) {
		return other.name === this.name && other.color === this.color;
	}

	toDOM() {
		const caret = document.createElement('span');
		caret.className = 'cm-peer';
		// The header of the draft has the names for screen readers.
		caret.setAttribute('aria-hidden', 'true');
		const bar = caret.appendChild(document.createElement('span'));
		bar.className = `cm-peer-bar ${this.color}`;
		const name = caret.appendChild(document.createElement('span'));
		name.className = `cm-peer-name ${this.color}`;
		name.textContent = visibleName(this.name);
		return caret;
	}
}

function peerCursors(view: EditorView, look: (cursor: DraftCursor) => PeerLook) {
	const ranges = [];
	for (const cursor of view.state.field(peers, false) ?? []) {
		const { name, color, selection } = look(cursor);
		const from = Math.min(cursor.anchor, cursor.head);
		const to = Math.max(cursor.anchor, cursor.head);
		if (to > from) ranges.push(Decoration.mark({ class: selection }).range(from, to));
		ranges.push(Decoration.widget({ widget: new Caret(name, color), side: -1 }).range(cursor.head));
	}
	return Decoration.set(ranges, true);
}

const draftLook = EditorView.theme({
	'&': { height: 'auto', minHeight: '0', backgroundColor: 'var(--background)' },
	'.cm-scroller': { maxHeight: '10rem' },
	// Room for the name over a cursor in the first line.
	'.cm-content': { minHeight: '3.5rem', padding: '14px 0 4px' },
	'.cm-line': { padding: '0 8px' },
	'.cm-placeholder': { color: 'var(--muted-foreground)' },
	'.cm-peer': { position: 'relative', display: 'inline-block', width: '0', height: '1.2em', verticalAlign: 'text-bottom' },
	'.cm-peer-bar': { position: 'absolute', top: '0', bottom: '0', left: '-1px', width: '2px' },
	'.cm-peer-name': {
		position: 'absolute',
		bottom: '100%',
		left: '-1px',
		maxWidth: '10rem',
		overflow: 'hidden',
		textOverflow: 'ellipsis',
		whiteSpace: 'nowrap',
		padding: '0 3px',
		borderRadius: '3px 3px 3px 0',
		fontFamily: "'Geist Variable', sans-serif",
		fontSize: '9px',
		lineHeight: '12px',
		color: 'white',
		pointerEvents: 'none',
		userSelect: 'none',
		unicodeBidi: 'isolate'
	}
});

export interface DraftOptions {
	/** What the editor is called, and the ID of what is said about it. */
	label(): string;
	describedBy: string;
	look(cursor: DraftCursor): PeerLook;
	/** The user has changed the text, or moved the cursor. */
	edited(): void;
	/** An input method is done. */
	composed(): void;
	/** Escape. */
	close(): void;
}

/** The setup of the editor of a shared draft, and what makes it read-only. See DraftLink for its state. */
export function draftSetup({ label, describedBy, look: peer, edited, composed, close }: DraftOptions) {
	/** The words of the editor, which can be written again in another language. */
	const words = new Compartment();
	const written = () => [
		placeholder(t('Write a prompt together')),
		EditorView.contentAttributes.of({ 'aria-label': label() })
	];
	return {
		reword: () => words.reconfigure(written()),
		extensions: [
			history(),
			drawSelection(),
			highlightSpecialChars({ specialChars: HIDDEN_CHARS, render: mark }),
			EditorView.lineWrapping,
			words.of(written()),
			keymap.of([{ key: 'Escape', run: () => (close(), true) }, ...historyKeymap, ...standardKeymap]),
			ViewPlugin.define(
				(view) => ({
					decorations: peerCursors(view, peer),
					update(u) {
						this.decorations = peerCursors(u.view, peer);
					}
				}),
				{ decorations: (plugin) => plugin.decorations }
			),
			EditorView.updateListener.of((u) => {
				if (u.transactions.some((tr) => !tr.annotation(Transaction.remote) && (tr.docChanged || tr.selection))) edited();
			}),
			// The editor takes in what the input method made a moment after the event.
			EditorView.domEventHandlers({ compositionend: () => void setTimeout(composed, 60) }),
			// Also while read-only, so that the keyboard still reaches the text to read and copy it. It is not only
			// then, because an editor that loses the attribute loses the focus.
			EditorView.contentAttributes.of({ tabindex: '0', 'aria-describedby': describedBy, spellcheck: 'true' }),
			look,
			draftLook
		],
		lock: (readOnly: boolean) =>
			readOnly
				? [
						EditorState.readOnly.of(true),
						EditorView.editable.of(false),
						EditorView.contentAttributes.of({ 'aria-readonly': 'true' })
					]
				: []
	};
}

/** An editor without a state, which the link to the draft gives it. */
export const createDraftView = () => new EditorView();

/** Whether an input method is putting a character together. */
export const composing = (view: EditorView) => view.composing || view.compositionStarted;

/** Draws the cursors of the others again, because their names have changed, with the words of draftSetup. */
export const redraw = (view: EditorView, words: StateEffect<unknown>) => view.dispatch({ effects: words });

const wikiLook = EditorView.theme({
	'.cm-content': { padding: '12px 0 40vh' },
	'.cm-line': { padding: '0 16px' }
});

const compactLook = EditorView.theme({
	'.cm-content': { padding: '8px 0', minHeight: '10rem' },
	'.cm-line': { padding: '0 10px' }
});

export interface WikiEditorOptions {
	text: string;
	label: string;
	/** Without the empty space below the text, for an editor that grows with it. */
	compact?: boolean;
	changed(text: string): void;
	save(): void;
}

export interface WikiEditor {
	/** Puts another text in place of all of it, or of a part. The user can undo that. */
	replace(text: string): void;
	/** Writes something at the cursor, in place of what is selected. */
	insert(make: (selected: string) => string): void;
	text(): string;
	focus(): void;
	destroy(): void;
}

/** An editor for a page of a wiki. Tab leaves it, as everywhere else in the window. */
export function createWikiEditor(parent: HTMLElement, { text, label, compact, changed, save }: WikiEditorOptions): WikiEditor {
	const language = new Compartment();
	const view = new EditorView({
		parent,
		state: EditorState.create({
			doc: Text.of(textLines(text)),
			extensions: [
				history(),
				drawSelection(),
				highlightSpecialChars({ specialChars: HIDDEN_CHARS, render: mark }),
				EditorView.lineWrapping,
				EditorState.phrases.of(phrases()),
				search({ top: true }),
				keymap.of([{ key: 'Mod-s', run: () => (save(), true), preventDefault: true }, ...searchKeymap, ...historyKeymap, ...standardKeymap]),
				syntaxHighlighting(highlight),
				language.of([]),
				EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'true' }),
				EditorView.updateListener.of((u) => {
					if (u.docChanged) changed(u.state.doc.toString());
				}),
				look,
				compact ? compactLook : wikiLook
			]
		})
	});
	let destroyed = false;
	if (canColor(textLines(text)))
		languageFor('page.md')
			?.load()
			.then((support) => {
				if (!destroyed) view.dispatch({ effects: language.reconfigure(support) });
			})
			.catch(() => {});
	return {
		replace(next) {
			const changes = textChanges(view.state.doc.toJSON(), textLines(next)).map((c) => ({ ...c, insert: Text.of(c.insert.split('\n')) }));
			if (changes.length) view.dispatch({ changes, userEvent: 'input' });
		},
		insert(make) {
			const { from, to } = view.state.selection.main;
			view.dispatch(view.state.replaceSelection(make(view.state.sliceDoc(from, to))));
			view.focus();
		},
		text: () => view.state.doc.toString(),
		focus: () => view.focus(),
		destroy() {
			destroyed = true;
			view.destroy();
		}
	};
}
