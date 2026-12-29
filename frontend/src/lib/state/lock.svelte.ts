import { on } from '#lib/infra/events.ts';
import { LockReason, OrganizationsService } from '#lib/infra/backend.ts';
import type { Lock } from '#lib/domain/types.ts';
import { errorText } from '#lib/domain/errors.ts';

/** Whether FoxTerm can be used, which needs an organization. The app decides, and refuses everything else meanwhile. */
class LockState {
	now = $state.raw<Lock>({ locked: true, reason: LockReason.$zero, problem: '', until: null });
	/** For what is said about the time that is left. */
	clock = $state(Date.now());

	#latest = 0;

	async load() {
		const turn = ++this.#latest;
		let next: Lock;
		try {
			next = await OrganizationsService.Lock();
		} catch (e) {
			next = { locked: true, reason: LockReason.Refused, problem: errorText(e), until: null };
		}
		if (turn === this.#latest) this.now = next;
	}

	/** Returns a function that stops it. */
	connect() {
		void this.load(); // something can have changed since the page was loaded
		const timer = setInterval(() => (this.clock = Date.now()), 30_000);
		const off = on('organizations', () => void this.load());
		return () => {
			clearInterval(timer);
			off();
		};
	}
}

export const lock = new LockState();
