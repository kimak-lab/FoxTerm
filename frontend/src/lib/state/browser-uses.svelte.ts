import { on } from '#lib/infra/events.ts';
import { BrowserService } from '#lib/infra/backend.ts';
import type { BrowserUse, Info, Project } from '#lib/domain/types.ts';
import { errorText } from '#lib/domain/errors.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

export type { BrowserUse };

/** A use with the terminal that it is of, as it is named now. */
export type TerminalUse = BrowserUse & { info?: Info };

/**
 * Which agents are using a browser of FoxTerm at this moment. Only terminals of this computer can: the
 * browser of another computer is on its screen.
 */
class BrowserUses {
	#list = $state.raw<BrowserUse[]>([]);
	/** The profiles whose browser agents control, whether one is connected to it or not. */
	#controlled = $state.raw<string[]>([]);
	/** For screen readers, after a browser was stopped. */
	announcement = $state('');
	/** Why the last Stop did not work. */
	error = $state('');

	/** Follows changes from the app. Returns a function that stops it. */
	connect() {
		let fresh = false;
		const off = on('browser-uses', (e) => {
			fresh = true;
			this.#list = e.data ?? [];
			void this.#loadControlled();
		});
		void BrowserService.Uses().then((list) => {
			if (!fresh) this.#list = list ?? [];
		});
		void this.#loadControlled();
		return off;
	}

	async #loadControlled() {
		this.#controlled = (await BrowserService.Controlled()) ?? [];
	}

	/** Whether agents can see the pages that the user opens with the profile now. */
	controls(profileId: string) {
		return this.#controlled.includes(profileId);
	}

	/** The use of the terminal, if its agent is using a browser. */
	of(terminalId: string) {
		return this.#list.find((u) => u.terminal === terminalId);
	}

	/** The uses by terminals of the project. */
	in(project: Project): Required<TerminalUse>[] {
		return this.#list.flatMap((u) => {
			const info = project.terminals?.find((terminal) => terminal.id === u.terminal);
			return info ? [{ ...u, info }] : [];
		});
	}

	/** The use of the profile, if an agent is using it. */
	ofProfile(profileId: string): TerminalUse | undefined {
		const use = this.#list.find((u) => u.profile === profileId);
		return use && { ...use, info: projects.local.flatMap((p) => p.terminals ?? []).find((info) => info.id === use.terminal) };
	}

	/** Cuts off every agent that has the browser of the profile. */
	async stop(use: TerminalUse) {
		this.announcement = this.error = '';
		try {
			await BrowserService.Stop(use.profile);
			this.announcement = t('Stopped the browser of {name}.', { name: use.info?.name ?? t('the agent') });
		} catch (e) {
			this.error = errorText(e);
		}
	}
}

export const browserUses = new BrowserUses();

/** Said where the user can open a page in a browser that agents control. */
export const watchedWarning = () => t('Agents control the browser of this profile now. They can see the page you open and what you type in it.');

/** What the Stop button does, as its tooltip says. */
export const stopTitle = () =>
	t('Cut off every session that has this browser profile, and close the browser. To give a session the browser again, end it and open it again.');
