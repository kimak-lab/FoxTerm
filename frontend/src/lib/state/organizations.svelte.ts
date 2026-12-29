import { on } from '#lib/infra/events.ts';
import { OrganizationsService, RemoteAccessService } from '#lib/infra/backend.ts';
import type { Account, GuestConnection, GuestRequest, Membership } from '#lib/domain/types.ts';
import { errorText } from '#lib/domain/errors.ts';

/** The servers that the user is signed in to. Only what this computer knows: nothing here asks a server. */
class Organizations {
	/** It is not shown before it is ready. */
	enabled = $state(false);
	accounts = $state.raw<Account[]>([]);
	memberships = $state.raw<Membership[]>([]);
	/** The projects of this computer that are shared with anybody now. */
	shared = $state.raw<string[]>([]);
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
		void this.#start();
		// Sharing also ends by itself, at its time.
		const timer = setInterval(() => this.enabled && void this.load(), 60_000);
		const offs = [on('organizations', () => void this.load()), on('remote-access', () => void this.#loadGuests())];
		return () => {
			clearInterval(timer);
			offs.forEach((off) => off());
		};
	}

	async #start() {
		this.enabled = await OrganizationsService.Enabled();
		if (this.enabled) await Promise.all([this.load(), this.#loadGuests()]);
	}

	/** Who watches a terminal of this computer now. They cannot hide it, unlike where they are otherwise. */
	watching(terminalId: string) {
		return this.guests.filter((g) => g.terminals?.includes(terminalId));
	}

	async #loadGuests() {
		if (!this.enabled) return;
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
			const [accounts, memberships, shared] = await Promise.all([
				OrganizationsService.Accounts(),
				OrganizationsService.Memberships(),
				OrganizationsService.SharedProjects()
			]);
			if (turn !== this.#latest) return;
			this.accounts = accounts ?? [];
			this.memberships = memberships ?? [];
			this.shared = shared ?? [];
			this.error = '';
		} catch (e) {
			if (turn === this.#latest) this.error = errorText(e);
		}
	}
}

export const organizations = new Organizations();
