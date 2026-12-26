/**
 * Sends typing one batch at a time, because calls to Go run in parallel and could change the order.
 * What is typed meanwhile is sent together, but never across two questions of an agent: each batch
 * has the ID of the question that was shown while it was typed.
 */
export class TypingQueue {
	#send: (data: string, confirmId: string) => Promise<unknown>;
	#waiting: { data: string; confirmId: string }[] = [];
	#sending = false;

	constructor(send: (data: string, confirmId: string) => Promise<unknown>) {
		this.#send = send;
	}

	async type(data: string, confirmId: string) {
		const last = this.#waiting.at(-1);
		if (last?.confirmId === confirmId) last.data += data;
		else this.#waiting.push({ data, confirmId });
		if (this.#sending) return;
		this.#sending = true;
		try {
			for (let batch; (batch = this.#waiting.shift()); ) await this.#send(batch.data, batch.confirmId);
		} catch {
			// The session is closed, or this answered a question that is gone. What was typed after it
			// was meant to follow it, so that is not sent either.
			this.#waiting = [];
		} finally {
			this.#sending = false;
		}
	}
}
