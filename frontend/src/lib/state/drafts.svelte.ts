/**
 * The shared drafts that this window has opened, by terminal. Each keeps its editor while the tile of the
 * terminal is away, so that the text, what undo takes back, and what is not sent yet stay.
 */
import { on } from '#lib/infra/events.ts';
import { SvelteSet } from 'svelte/reactivity';
import { SessionService } from '#lib/infra/backend.ts';
import { BADGE_COLORS, colorOf, nameOf, SELECTION_COLORS } from '#lib/domain/people.ts';
import { presence } from '#lib/state/presence.svelte.ts';
import type { DraftCursor, DraftLink, DraftStatus } from '#lib/infra/shared-draft.ts';
import { focusTerminal } from '#lib/state/terminal.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** The terminals whose shared draft is shown. */
export const openDrafts = new SvelteSet<string>();

/** The name of who has a cursor, as the list of people has it. */
export function writerName(terminal: string, cursor: Pick<DraftCursor, 'who' | 'person'>) {
	const someone = presence.of(terminal).find((p) => p.id === cursor.who);
	return someone ? nameOf(someone) : cursor.person.name || t('Someone');
}

/** Loaded only once a draft is opened, because CodeMirror is large. */
const load = () => Promise.all([import('#lib/infra/editor.ts'), import('#lib/infra/shared-draft.ts')]);
type Modules = Awaited<ReturnType<typeof load>>;

export class Draft {
	status = $state.raw<DraftStatus>({ connection: 'opening', denied: false, error: '', aside: '', cursors: [], synced: false, empty: true, asks: [] });
	/** Something was just not added, because the draft would have become too long. */
	full = $state(false);
	readonly link: DraftLink;
	readonly view;
	/** Takes the keyboard once it is on screen. */
	wantsFocus = false;
	#focused = false;
	#editor: Modules[0];
	#setup: ReturnType<Modules[0]['draftSetup']>;
	#release?: ReturnType<typeof setTimeout>;
	#full?: ReturnType<typeof setTimeout>;

	constructor([editor, shared]: Modules, terminal: string, name: string, describedBy: string) {
		this.#editor = editor;
		const view = editor.createDraftView();
		this.view = view;
		const setup = (this.#setup = editor.draftSetup({
			label: () => t('Shared draft for {name}', { name }),
			describedBy,
			look: (cursor) => {
				const color = colorOf(cursor.who);
				return { name: writerName(terminal, cursor), color: BADGE_COLORS[color], selection: SELECTION_COLORS[color] };
			},
			edited: () => this.link.edited(),
			composed: () => this.link.composed(),
			close: () => closeDraft(terminal)
		}));
		this.link = new shared.DraftLink({
			terminal,
			view,
			host: {
				open: (args) => SessionService.OpenDraft(args),
				push: (args) => SessionService.PushDraft(args),
				close: (id) => SessionService.CloseDraft(id)
			},
			extensions: setup.extensions,
			lock: setup.lock,
			composing: () => editor.composing(view),
			full: () => {
				this.full = true;
				clearTimeout(this.#full);
				this.#full = setTimeout(() => (this.full = false), 5000);
			},
			status: (status) => (this.status = status)
		});
		view.dom.addEventListener('focusin', () => (this.#focused = true));
		// Not when the editor itself is moved, which loses the focus too.
		view.dom.addEventListener('focusout', () => queueMicrotask(() => view.dom.isConnected && (this.#focused = false)));
	}

	/** Shows the editor inside an element. Returns a function that takes it away. */
	attach(element: HTMLElement) {
		clearTimeout(this.#release);
		element.append(this.view.dom);
		this.link.resume();
		if (this.wantsFocus || this.#focused) {
			this.wantsFocus = false;
			setTimeout(() => this.view.focus());
		}
		return () => {
			// A tile that is moved or maximized shows it again right away.
			this.#release = setTimeout(() => this.link.suspend());
		};
	}

	/** After the names of people have changed, and each time it is shown, for the language of the page. */
	redraw() {
		this.#editor.redraw(this.view, this.#setup.reword());
	}
}

const drafts = new Map<string, Draft>();
/** The ones that were asked for by the user, and are still loading. */
const focus = new Set<string>();
let listening = false;

/** The draft of a terminal. describedBy is the ID of what is said about the editor. */
export async function draftOf(terminal: string, name: string, describedBy: string) {
	const modules = await load();
	if (!listening) {
		listening = true;
		// Also the events that come before the answer to opening, which the link keeps.
		on('draft', (e) => drafts.get(e.data.terminal)?.link.receive(e.data));
	}
	let draft = drafts.get(terminal);
	if (!draft) drafts.set(terminal, (draft = new Draft(modules, terminal, name, describedBy)));
	if (focus.delete(terminal)) draft.wantsFocus = true;
	return draft;
}

export function showDraft(terminal: string) {
	focus.add(terminal);
	openDrafts.add(terminal);
}

/** Hides the draft, and gives the keyboard back to the terminal. */
export function closeDraft(terminal: string) {
	openDrafts.delete(terminal);
	focus.delete(terminal);
	focusTerminal(terminal);
}
