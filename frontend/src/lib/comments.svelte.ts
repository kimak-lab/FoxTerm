/** Which terminals have comments, which of them show them, and what is being written. */
import { Events } from '@wailsio/runtime';
import { SvelteMap, SvelteSet } from 'svelte/reactivity';
import { SessionService } from '../../bindings/foxterm';
import type { CommentCount } from '../../bindings/foxterm/internal/remote/api';
import { quoteOf } from '#lib/comments.ts';
import type { Info } from '#lib/projects.svelte.ts';
import { focusTerminal, selectedText, setSelectionListener } from '#lib/terminal.ts';

/** What the user writes on a terminal and has not added yet. */
export class Writing {
	text = $state('');
	quote = $state('');
	/** The quote was too long, and its end is left out. */
	cut = $state(false);
	/** The thread that is replied to, "" for none, and the reply. */
	replyTo = $state('');
	reply = $state('');
}

class Comments {
	/** By computer, "" for this one. A computer is only in it if it keeps comments and is connected. */
	#counts = $state.raw<Partial<Record<string, CommentCount[] | null>>>({});
	/** The terminals whose comments are shown. */
	readonly open = new SvelteSet<string>();
	/** The terminals that have text selected. */
	readonly #selected = new SvelteSet<string>();
	/** By project and name, so that it stays when the terminal is opened again. */
	readonly #writing = new Map<string, Writing>();
	/** The panel that takes the keyboard once it is on screen. */
	#focus = new SvelteMap<string, true>();

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = Events.On('comments', (e) => {
			fresh = true;
			this.#counts = e.data ?? {};
		});
		void SessionService.CommentCounts().then((counts) => {
			if (!fresh) this.#counts = counts ?? {};
		});
		setSelectionListener((id, selected) => (selected ? this.#selected.add(id) : this.#selected.delete(id)));
		return off;
	}

	#on(id: string) {
		return this.#counts[id.includes(':') ? id.slice(0, id.indexOf(':')) : ''];
	}

	/** Whether the computer of a terminal keeps comments, and can be reached. */
	supported(id: string) {
		return !!this.#on(id);
	}

	/** The count of a terminal, if it has comments. */
	of(id: string) {
		return this.#on(id)?.find((c) => c.terminal === id);
	}

	selected(id: string) {
		return this.#selected.has(id);
	}

	writing(t: Info) {
		const key = `${t.projectId}\n${t.name}`;
		let writing = this.#writing.get(key);
		if (!writing) this.#writing.set(key, (writing = new Writing()));
		return writing;
	}

	/** Puts the selected text of a terminal into the new comment. */
	quote(t: Info) {
		const { quote, cut } = quoteOf(selectedText(t.id));
		if (!quote) return false;
		const writing = this.writing(t);
		writing.quote = quote;
		writing.cut = cut;
		return true;
	}

	/** Shows the comments of a terminal, with the selected text as the quote of a new one. */
	show(t: Info) {
		if (this.#selected.has(t.id)) this.quote(t);
		this.#focus.set(t.id, true);
		this.open.add(t.id);
	}

	/** Whether the panel that was just asked for takes the keyboard. It answers once. */
	takeFocus(id: string) {
		return this.#focus.delete(id);
	}

	/** Hides them, and gives the keyboard back to the terminal. */
	close(id: string) {
		this.open.delete(id);
		this.#focus.delete(id);
		focusTerminal(id);
	}
}

export const comments = new Comments();
