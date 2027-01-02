/** How long what was typed can wait before it is kept on this computer. */
const KEEP = 800;

/** Keeps what somebody writes soon after they have typed it, one after the other, so that an older text never comes last. */
export class DraftKeeper {
	readonly #waiting = new Map<string, () => Promise<unknown>>();
	readonly #failed: (error: unknown) => void;
	#timer: ReturnType<typeof setTimeout> | undefined;
	#last: Promise<void> = Promise.resolve();

	constructor(failed: (error: unknown) => void) {
		this.#failed = failed;
	}

	/** Runs write soon, unless there is a newer one for the same text by then. */
	later(name: string, write: () => Promise<unknown>) {
		this.#waiting.set(name, write);
		this.#timer ??= setTimeout(() => void this.now(), KEEP);
	}

	/** Does all that waits. */
	now(): Promise<void> {
		clearTimeout(this.#timer);
		this.#timer = undefined;
		const list = [...this.#waiting.values()];
		this.#waiting.clear();
		for (const write of list) this.#last = this.#last.then(write).then(() => {}, this.#failed);
		return this.#last;
	}

	/** Leaves out what waits for a text, and is done once nothing is being written. */
	forget(name: string) {
		this.#waiting.delete(name);
		return this.#last;
	}
}
