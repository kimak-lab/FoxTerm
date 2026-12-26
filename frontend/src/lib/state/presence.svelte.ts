import { on } from '#lib/infra/events.ts';
import { SessionService } from '#lib/infra/backend.ts';
import { SvelteSet } from 'svelte/reactivity';
import { others, type Someone } from '#lib/domain/people.ts';
import { sender } from '#lib/domain/visible.ts';

/** Only this window needs it, so it is not one of the app's settings. */
const HIDE_KEY = 'hide-where-i-am';

/** Who is connected, and where they are. Only the app knows: the page shows what it says. */
class Presence {
	/** By computer, "" for this one. */
	#lists = $state.raw<Partial<Record<string, Someone[] | null>>>({});
	/** Whether others only learn that the user is connected, and not where. */
	hidden = $state(localStorage.getItem(HIDE_KEY) === 'true');
	/** The computers, "" for this one, that someone else has been connected to since the window started. */
	#company = new SvelteSet<string>();

	#report = sender(([project, terminal, scroll, hidden]: [string, string, number, boolean]) =>
		SessionService.SetPlace(project, terminal, scroll, hidden)
	);

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = on('presence', (e) => {
			fresh = true;
			this.#take(e.data);
		});
		void SessionService.People().then((lists) => {
			if (!fresh) this.#take(lists);
		});
		return off;
	}

	#take(lists: Partial<Record<string, Someone[] | null>> | null) {
		this.#lists = lists ?? {};
		for (const [computer, list] of Object.entries(this.#lists)) {
			if (list && others(list).length) this.#company.add(computer);
		}
	}

	/**
	 * Whether someone else is or was connected to the computer of a terminal. A user who works alone is not
	 * shown what is only for working with others.
	 */
	hadCompany(id: string) {
		return this.#company.has(id.includes(':') ? id.slice(0, id.indexOf(':')) : '');
	}

	/** Who is connected to a computer, "" for this one, also the user. */
	on(computerId = ''): Someone[] {
		return this.#lists[computerId] ?? [];
	}

	/** Who is connected to the computer that a project or terminal belongs to. */
	of(id: string) {
		return this.on(id.includes(':') ? id.slice(0, id.indexOf(':')) : '');
	}

	/** Who follows the view of the user, on any computer. */
	followers(): Someone[] {
		return Object.values(this.#lists).flatMap((list) => list?.filter((p) => p.follows) ?? []);
	}

	/** Whether someone on the computer of a terminal follows the view of the user. */
	followedAt(id: string) {
		return this.of(id).some((p) => p.follows);
	}

	/**
	 * Tells the app where the user is: the project on display and the terminal that receives typing. scroll is how
	 * far that terminal is scrolled up, which only those who follow the user are told.
	 */
	report(project: string, terminal: string, scroll: number) {
		this.#report([project, terminal, scroll, this.hidden]);
	}

	setHidden(hidden: boolean) {
		this.hidden = hidden;
		localStorage.setItem(HIDE_KEY, String(hidden));
	}
}

export const presence = new Presence();
