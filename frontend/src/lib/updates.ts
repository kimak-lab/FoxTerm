/** Something new in a terminal, for one of its viewers. */
export interface Output {
	id: string;
	viewer: string;
	seq: number;
	data: string;
}

/** Puts the output for one viewer in order. */
export class OutputOrder {
	#write: (data: string) => void;
	#viewer: string | undefined;
	#next = 0;
	#held: Output[] = [];

	constructor(write: (data: string) => void) {
		this.#write = write;
	}

	/** Takes output of the terminal. Output that arrives before the screen, or out of order, is held back. */
	receive(output: Output) {
		if (this.#viewer !== undefined && (output.viewer !== this.#viewer || output.seq < this.#next)) return;
		this.#held.push(output);
		this.#flush();
	}

	/** Starts with the first output after the screen, which has the number seq. */
	start(viewer: string, seq: number) {
		this.#viewer = viewer;
		this.#next = seq + 1;
		this.#held = this.#held.filter((o) => o.viewer === viewer && o.seq > seq);
		this.#flush();
	}

	#flush() {
		if (this.#viewer === undefined) return;
		for (let i; (i = this.#held.findIndex((o) => o.seq === this.#next)) >= 0; this.#next++) {
			this.#write(this.#held.splice(i, 1)[0].data);
		}
	}
}
