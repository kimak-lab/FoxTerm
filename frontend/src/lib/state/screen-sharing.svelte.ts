import { on } from '#lib/infra/events.ts';
import { RemoteAccessService } from '#lib/infra/backend.ts';
import type { ScreenSharing as Sharing } from '#lib/domain/types.ts';
import { errorText } from '#lib/domain/errors.ts';

/** What is shared of the screen of this computer. */
class ScreenSharing {
	/** Nothing is shared while it is not set. */
	now = $state.raw<Sharing | null>(null);
	error = $state('');

	readonly viewers = $derived(this.now?.viewers ?? []);
	readonly holder = $derived(this.viewers.find((v) => v.deviceId === this.now?.holder));
	readonly what = $derived(this.now?.kind === 'window' ? 'window' : 'screen');
	/** Who watches, in words. */
	readonly text = $derived(
		this.viewers.length === 0
			? `The ${this.what} is shared, nobody watches`
			: `${this.viewers.map((v) => v.name).join(', ')} ${this.viewers.length === 1 ? 'watches' : 'watch'} this ${this.what}` +
					(this.holder ? ` · ${this.holder.name} has control` : '')
	);

	#latest = 0;

	connect() {
		void this.#load();
		return on('remote-access', () => void this.#load());
	}

	async #load() {
		const turn = ++this.#latest;
		try {
			const now = await RemoteAccessService.Screen();
			if (turn === this.#latest) this.now = now;
		} catch (e) {
			this.error = errorText(e);
		}
	}

	async #do(action: () => Promise<unknown>) {
		this.error = '';
		try {
			await action();
		} catch (e) {
			this.error = errorText(e);
		}
	}

	stop() {
		return this.#do(() => RemoteAccessService.StopScreen());
	}

	takeBack() {
		return this.#do(() => RemoteAccessService.TakeBackScreen());
	}
}

export const screenSharing = new ScreenSharing();
