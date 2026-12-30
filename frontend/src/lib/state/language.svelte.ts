/**
 * Language support as the files panel uses it. Only Go talks to the language servers, and only for
 * projects of this computer that the user has turned it on for.
 *
 * Asking for a definition, hover, or diagnostics starts a server, so nothing is asked but what the
 * user sees or does. Status starts nothing.
 */
import { LanguageService } from '#lib/infra/backend.ts';
import type { Location, LanguageServers as Status } from '#lib/domain/types.ts';
import type { Position, Problem } from '#lib/domain/lsp.ts';
import { errorText } from '#lib/domain/errors.ts';
import { t } from '#lib/domain/i18n/index.ts';

// A page that was here before this one was loaded again may have left servers running.
void LanguageService.Stop('').catch(() => {});

/** What could run for one project, what the user has allowed, and what runs. */
export class LanguageStatus {
	status = $state.raw<Status>();
	error = $state('');
	/** The latest call, because answers can arrive in another order. */
	#request = 0;

	readonly projectId: string;

	constructor(projectId: string) {
		this.projectId = projectId;
	}

	async refresh(): Promise<void> {
		const request = ++this.#request;
		try {
			const status = await LanguageService.Status(this.projectId);
			if (request !== this.#request) return;
			this.status = status;
			this.error = '';
		} catch (e) {
			if (request === this.#request) this.error = errorText(e);
		}
	}
}

/** What the user is told after asking for something. */
export interface Answer {
	text: string;
	/** Definitions to choose from, when there is more than one. */
	places?: Location[];
	/** Files that are not opened, because they are not files of the project. */
	outside?: string[];
}

/** A call that the page can give up on. */
type Call<T> = Promise<T> & { cancel(): unknown };

/** Waiting shorter than this is not worth a mark on screen. */
const SLOW = 300;

/** The questions about the file that one viewer shows. */
export class FileLanguage {
	/** The errors and warnings of the file, once they are known. */
	problems = $state.raw<Problem[]>();
	/** Why the errors and warnings could not be asked for. */
	failure = $state('');
	answer = $state.raw<Answer>();
	/** An answer is taking a while. */
	slow = $state(false);
	/** The user has asked for a definition, and it is not there yet. */
	asking = $state(false);

	#projectId: string;
	#path: string;
	#open: (place: Location) => void;
	#calls: { check?: Call<unknown>; definition?: Call<unknown>; hover?: Call<unknown> } = {};
	#waiting = 0;
	#timer: ReturnType<typeof setTimeout> | undefined;
	/** The errors have to be asked for again once the answer that is awaited is there. */
	#again = false;

	constructor(projectId: string, path: string, open: (place: Location) => void) {
		this.#projectId = projectId;
		this.#path = path;
		this.#open = open;
	}

	/** Waits for a call, unless another one of its kind has taken its place. */
	async #wait<T>(kind: 'check' | 'definition' | 'hover', call: Call<T>): Promise<{ value: T } | { error: string } | undefined> {
		this.#calls[kind]?.cancel();
		this.#calls[kind] = call;
		this.asking = !!this.#calls.definition;
		if (this.#waiting++ === 0) this.#timer = setTimeout(() => (this.slow = true), SLOW);
		let result: { value: T } | { error: string };
		try {
			result = { value: await call };
		} catch (e) {
			result = { error: errorText(e) };
		}
		if (--this.#waiting === 0) {
			clearTimeout(this.#timer);
			this.slow = false;
		}
		if (this.#calls[kind] !== call) return undefined;
		this.#calls[kind] = undefined;
		this.asking = !!this.#calls.definition;
		return result;
	}

	/**
	 * Asks for the errors and warnings. There is one call at a time: a server that asks for this again
	 * while it answers, or a file that keeps changing, would else never get an answer through.
	 */
	async check(): Promise<void> {
		if (this.#calls.check) {
			this.#again = true;
			return;
		}
		do {
			this.#again = false;
			const result = await this.#wait('check', LanguageService.Diagnostics(this.#projectId, this.#path));
			if (!result) return;
			if ('error' in result) {
				this.failure = result.error;
			} else {
				this.failure = '';
				this.problems = result.value ?? [];
			}
		} while (this.#again);
	}

	/** Returns what there is to say about a place, or "". */
	async hover({ line, column }: Position): Promise<{ text: string } | { error: string } | undefined> {
		const result = await this.#wait('hover', LanguageService.Hover(this.#projectId, this.#path, line, column));
		return result && ('error' in result ? result : { text: result.value });
	}

	/** Goes to where what is at a place is defined, or says why not. */
	async definition({ line, column }: Position): Promise<void> {
		this.answer = undefined;
		const result = await this.#wait('definition', LanguageService.Definition(this.#projectId, this.#path, line, column));
		if (!result) return;
		if ('error' in result) {
			this.answer = { text: result.error };
			return;
		}
		const places = result.value.locations ?? [];
		const outside = result.value.outside ?? [];
		if (places.length === 1 && !outside.length) {
			this.#open(places[0]);
		} else if (places.length) {
			this.answer = { text: t('Defined in more than one place:'), places, outside };
		} else if (outside.length) {
			this.answer = { text: t('Defined outside of the project, so it is not opened:'), outside };
		} else {
			this.answer = { text: t('No definition was found here.') };
		}
	}

	/** Gives up on what the user has asked for, or closes its answer. Returns false if there is none. */
	dismiss(): boolean {
		const asked = !!(this.#calls.definition || this.#calls.hover || this.answer);
		this.#drop('definition');
		this.#drop('hover');
		this.answer = undefined;
		return asked;
	}

	/** Gives up on all that is awaited. */
	close(): void {
		this.dismiss();
		this.#drop('check');
	}

	/** Forgets everything, because support has been turned off, or the viewer is gone. */
	reset(): void {
		this.close();
		this.failure = '';
		if (this.problems) this.problems = [];
	}

	#drop(kind: 'check' | 'definition' | 'hover'): void {
		this.#calls[kind]?.cancel();
		this.#calls[kind] = undefined;
		this.asking = !!this.#calls.definition;
	}
}
