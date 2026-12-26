/**
 * The CodeMirror setup of the file viewer. It is large, so it is only imported once a file is opened.
 */
import { standardKeymap } from '@codemirror/commands';
import { bracketMatching, HighlightStyle, syntaxHighlighting } from '@codemirror/language';
import { highlightSelectionMatches, openSearchPanel, search, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState, StateEffect, StateField, Text } from '@codemirror/state';
import {
	Decoration,
	drawSelection,
	EditorView,
	highlightSpecialChars,
	keymap,
	lineNumbers,
	type DecorationSet
} from '@codemirror/view';
import { tags as t } from '@lezer/highlight';
import type { ITheme } from '@xterm/xterm';
import { languageFor } from '#lib/languages.ts';
import { visibleName } from '#lib/names.ts';
import { darkTheme, lightTheme } from '#lib/terminal.ts';
import { canColor, codePoint, HIDDEN_CHARS, keptLine, lineHunks, textChanges, textLines } from '#lib/viewer.ts';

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
	{ tag: [t.comment, t.meta], color: 'var(--code-comment)' },
	{ tag: [t.keyword, t.self], color: 'var(--code-keyword)' },
	{ tag: [t.string, t.special(t.string), t.regexp, t.attributeValue, t.inserted], color: 'var(--code-string)' },
	{ tag: [t.number, t.bool, t.atom, t.color, t.constant(t.variableName)], color: 'var(--code-number)' },
	{ tag: [t.function(t.variableName), t.function(t.propertyName), t.labelName], color: 'var(--code-name)' },
	{ tag: [t.typeName, t.className, t.namespace, t.tagName], color: 'var(--code-type)' },
	{ tag: [t.propertyName, t.attributeName, t.deleted, t.invalid], color: 'var(--code-property)' },
	{ tag: t.heading, color: 'var(--code-name)', fontWeight: 'bold' },
	{ tag: t.strong, fontWeight: 'bold' },
	{ tag: t.emphasis, fontStyle: 'italic' },
	{ tag: t.link, textDecoration: 'underline' },
	{ tag: t.strikethrough, textDecoration: 'line-through' }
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
	'.cm-button:active': { backgroundImage: 'none' }
});

/** A character that cannot be seen is shown as its number. */
function mark(code: number) {
	const span = document.createElement('span');
	const description = `Hidden character ${codePoint(code)}`;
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

export interface Viewer {
	view: EditorView;
	/** Takes in another text of the same file. What is seen, selected, and searched for stays. */
	update(text: string): void;
	/** Takes the keyboard, and goes to a line and column, both counted from 1, if a line is given. */
	jump(line?: number, column?: number): void;
	/** Opens the search of the file, or goes back to it. */
	search(): void;
	destroy(): void;
}

export interface ViewerOptions {
	/** The path of the file in the project, which also tells its language. */
	path: string;
	text: string;
	/** Where to scroll to, from an earlier call of onscroll for the same text. */
	scroll?: StateEffect<unknown>;
	onscroll?: (scroll: StateEffect<unknown>) => void;
}

/** Shows a text inside parent, where nothing that the user does can change it. */
export function createViewer(parent: HTMLElement, { path, text, scroll, onscroll }: ViewerOptions): Viewer {
	const language = new Compartment();
	const lines = textLines(text);
	/** The line to keep where it is once the new text has been measured, and how far down it was. */
	let keep: { pos: number; offset: number } | undefined;
	/**
	 * The line that was put in its place last, and the scroll position that this gave. The browser
	 * rounds that position, so measuring it again would move the text a little with every new one.
	 */
	let put: { pos: number; offset: number; scrollTop: number } | undefined;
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
				EditorView.contentAttributes.of({ tabindex: '0', 'aria-label': `Content of ${visibleName(path)}` }),
				lineNumbers(),
				highlightSpecialChars({ specialChars: HIDDEN_CHARS, render: mark }),
				drawSelection(),
				bracketMatching(),
				search({ top: true }),
				highlightSelectionMatches(),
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

	return {
		view,
		update,
		jump,
		search() {
			openSearchPanel(view);
		},
		destroy() {
			destroyed = true;
			view.scrollDOM.removeEventListener('scroll', scrolled);
			view.destroy();
		}
	};
}
