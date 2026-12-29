import { on } from '#lib/infra/events.ts';
import { OrganizationsService, RemoteAccessService } from '#lib/infra/backend.ts';
import type { Account, GuestConnection, GuestRequest, Home, Membership } from '#lib/domain/types.ts';
import { errorText } from '#lib/domain/errors.ts';
import { focusOf, homeOf, keyOf, type Place } from '#lib/domain/focus.ts';

/** Only this window needs to know which organization the user looks at, and the app does not act on it. */
const FOCUS_KEY = 'organization';

/** The servers that the user is signed in to. Only what this computer knows: nothing here asks a server. */
class Organizations {
	accounts = $state.raw<Account[]>([]);
	memberships = $state.raw<Membership[]>([]);
	/** The projects of this computer that are shared with anybody now. */
	shared = $state.raw<string[]>([]);
	/** Which organization the projects of this computer belong to. */
	homes = $state.raw<Home[]>([]);
	#chosen = $state(localStorage.getItem(FOCUS_KEY) ?? '');
	/** The organization that the window shows now, or undefined if the user is in at most one. */
	focus = $derived(focusOf(this.memberships, this.#chosen));
	/** Who is connected to this computer because something is shared with them. */
	guests = $state.raw<GuestConnection[]>([]);
	/** Who waits to be let in over the internet. */
	requests = $state.raw<GuestRequest[]>([]);
	/** The one that the user looks at now. */
	comparing = $state('');
	error = $state('');

	#latest = 0;
	#latestGuests = 0;

	connect() {
		void this.load();
		void this.#loadGuests();
		// Sharing also ends by itself, at its time.
		const timer = setInterval(() => void this.load(), 60_000);
		const offs = [on('organizations', () => void this.load()), on('remote-access', () => void this.#loadGuests())];
		return () => {
			clearInterval(timer);
			offs.forEach((off) => off());
		};
	}

	/** Who watches a terminal of this computer now. They cannot hide it, unlike where they are otherwise. */
	watching(terminalId: string) {
		return this.guests.filter((g) => g.terminals?.includes(terminalId));
	}

	/** The organization that a project of this computer belongs to, if the user is in one. */
	homeOf(projectId: string) {
		return homeOf(projectId, this.homes, this.memberships);
	}

	/** Use projects.focusOn, which also changes the project on display. */
	choose(key: string) {
		this.#chosen = key;
		localStorage.setItem(FOCUS_KEY, key);
	}

	/** Lets a project of this computer belong to an organization, or to none. */
	async moveProject(projectId: string, to: Place | undefined) {
		await OrganizationsService.MoveProject(projectId, to?.account ?? '', to?.org ?? '');
		await this.load();
	}

	/** Who loses access to a project if it moves there. */
	async losing(projectId: string, to: Place | undefined) {
		const shares = (await OrganizationsService.Shares(projectId)) ?? [];
		return shares.filter((s) => !s.over && keyOf(s) !== keyOf(to));
	}

	async #loadGuests() {
		const turn = ++this.#latestGuests;
		try {
			const state = await RemoteAccessService.State();
			if (turn !== this.#latestGuests) return;
			this.guests = state.guests ?? [];
			this.requests = state.requests ?? [];
		} catch {
			// The settings of remote access show why.
		}
	}

	async load() {
		const turn = ++this.#latest;
		try {
			const [accounts, memberships, shared, homes] = await Promise.all([
				OrganizationsService.Accounts(),
				OrganizationsService.Memberships(),
				OrganizationsService.SharedProjects(),
				OrganizationsService.ProjectHomes()
			]);
			if (turn !== this.#latest) return;
			this.accounts = accounts ?? [];
			this.memberships = memberships ?? [];
			this.shared = shared ?? [];
			this.homes = homes ?? [];
			this.error = '';
		} catch (e) {
			if (turn === this.#latest) this.error = errorText(e);
		}
	}
}

export const organizations = new Organizations();
