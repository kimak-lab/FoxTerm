import { tick, untrack } from 'svelte';
import { SvelteMap } from 'svelte/reactivity';
import { SessionService } from '#lib/infra/backend.ts';
import { filesPanel, type ProjectFiles } from '#lib/state/files.svelte.ts';
import { endedText, followingText, mayStart, stopsFollowing, viewOf } from '#lib/domain/follow.ts';
import { nameOf, type Someone } from '#lib/domain/people.ts';
import { presence } from '#lib/state/presence.svelte.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import type { Info, Project } from '#lib/domain/types.ts';
import { scrollTerminal, setScrollListener, setWatching } from '#lib/state/terminal.ts';
import { sender } from '#lib/domain/visible.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** How long what has ended following, or kept it from starting, stays on screen. */
const NOTICE_MS = 6000;

/** Where typing goes, for the rule that following does not start while the user types. */
const TYPES_TEXT = '.xterm, input, textarea, [contenteditable="true"]';

/** What following has changed about the window of the user, to put back. */
interface Before {
	projectId: string;
	maximized?: string;
	/** The files panels that were over the terminals. */
	files: Set<ProjectFiles>;
}

/**
 * Whose view this window follows: it shows the same project and terminal, scrolled as far. The first key, turn of
 * the wheel, or click ends it. It never types, sends no size, and moves no focus while it lasts.
 */
class Follow {
	#target = $state.raw<{ computer: string; id: string; name: string }>();
	/** How far each terminal is scrolled up, by ID, for those who follow this window. */
	#offsets = new SvelteMap<string, number>();
	/** What screen readers are told once following has ended, or did not start. */
	announcement = $state('');
	/** What has to be seen: why following has ended by itself, or did not start. */
	notice = $state('');
	#noticeTimer: ReturnType<typeof setTimeout> | undefined;
	#before: Before | undefined;
	/** The terminal that has been scrolled into view. */
	#shown: string | undefined;
	#typed: number | undefined;
	#report = sender(([computer, id]: [string, string]) => SessionService.SetFollow(computer, id));

	/** The name of who is followed, or "". */
	get name() {
		return this.#target?.name ?? '';
	}

	/** Who is followed, as the computer says now. */
	#person = $derived.by(() => {
		const target = this.#target;
		return target && presence.on(target.computer).find((p) => p.id === target.id);
	});

	/** What the window says while it follows, or "". */
	text = $derived.by(() => {
		if (!this.#target) return '';
		return followingText(this.#target.name, !!this.#person && !!viewOf(this.#person, projects.list));
	});

	get active() {
		return !!this.#target;
	}

	/** How far a terminal of this window is scrolled up from its bottom, in lines. */
	offsetOf(terminalId: string) {
		return this.#offsets.get(terminalId) ?? 0;
	}

	/** Starts following a person of a computer, "" for this one. Returns false if the user is typing. */
	start(computer: string, person: Someone) {
		if (!mayStart(this.#typed, performance.now())) {
			this.#tell(t('Finish typing before you follow someone.'));
			return false;
		}
		this.stop('');
		this.#before = { projectId: projects.project?.id ?? '', maximized: projects.maximized?.name, files: new Set() };
		this.#shown = undefined;
		this.#clearNotice();
		projects.visiting = true;
		setWatching(true);
		this.#target = { computer, id: person.id, name: nameOf(person) };
		this.#report([computer, person.id]);
		// The keyboard stays out of the terminals: what is typed now only ends following.
		void tick().then(() => document.querySelector<HTMLElement>('[data-following] button')?.focus());
		return true;
	}

	/** Ends following, and puts back how the user had arranged their tiles. why is shown, if it is given. */
	stop(why?: string) {
		const target = this.#target;
		const before = this.#before;
		if (!target || !before) return;
		this.#target = undefined;
		this.#before = undefined;
		// Where the other one was can belong to an organization that this window does not show.
		if (projects.project && !projects.shown(projects.project.id)) projects.show(before.projectId);
		projects.visiting = false;
		if (projects.project?.id === before.projectId) projects.maximize(before.maximized);
		for (const files of before.files) files.maximized = true;
		setWatching(false);
		this.#report(['', '']);
		if (why) this.#tell(why);
		else if (why === undefined) this.announcement = t('Stopped following {name}.', { name: target.name });
	}

	/**
	 * Follows what the computers say, and what the user does. focusBack is called when the user ends following with
	 * Escape or Stop, to give the keyboard a place that types nowhere. Returns a function that stops it.
	 */
	connect(focusBack: () => void) {
		// The app may still have what the page followed before a reload.
		void SessionService.SetFollow('', '');
		setScrollListener((id, lines) => {
			if (lines) this.#offsets.set(id, lines);
			else this.#offsets.delete(id);
		});
		$effect(() => this.#apply());

		const listening = new AbortController();
		const options = { capture: true, signal: listening.signal };
		const onControl = (target: EventTarget | null) => target instanceof Element && !!target.closest('[data-following]');
		/** What ends following does nothing else. */
		const end = (e: Event) => {
			e.preventDefault();
			e.stopImmediatePropagation();
			untrack(() => this.stop());
		};

		addEventListener(
			'keydown',
			(e) => {
				if (!stopsFollowing(e.key)) return;
				if (!this.#target) {
					if (e.target instanceof Element && e.target.closest(TYPES_TEXT)) this.#typed = performance.now();
					return;
				}
				const back = e.key === 'Escape' || (onControl(e.target) && (e.key === 'Enter' || e.key === ' '));
				end(e);
				if (back) focusBack();
			},
			options
		);
		for (const type of ['paste', 'drop', 'beforeinput', 'compositionstart']) {
			addEventListener(
				type,
				(e) => {
					if (this.#target) end(e);
					else this.#typed = performance.now();
				},
				options
			);
		}
		// The wheel would type arrow keys into a program without support for the mouse.
		addEventListener('wheel', (e) => this.#target && end(e), { ...options, passive: false });
		// A click does what it does, after following has ended.
		addEventListener('pointerdown', (e) => !onControl(e.target) && this.stop(), options);
		// The user has moved the keyboard into a terminal, such as with Tab.
		addEventListener('focusin', (e) => e.target instanceof Element && e.target.closest('[data-tile]') && this.stop(), options);

		return () => {
			listening.abort();
			this.stop('');
		};
	}

	/** Shows where the followed one is, each time that changes. */
	#apply() {
		const target = this.#target;
		if (!target) return;
		const person = this.#person;
		if (!person || !person.canFollow) return untrack(() => this.stop(endedText(target.name, person)));
		const place = viewOf<Info, Project>(person, projects.list);
		// Somewhere this window cannot show: it stays where it is.
		if (!place) return;
		untrack(() => this.#show(place.project, place.terminal, person.scroll ?? 0));
	}

	#show(project: Project, terminal: Info | undefined, lines: number) {
		const files = filesPanel.of(project);
		if (files.open && files.maximized) {
			files.maximized = false;
			this.#before?.files.add(files);
		}
		if (!terminal) return projects.show(project.id);
		projects.select(terminal);
		scrollTerminal(terminal.id, lines);
		if (this.#shown === terminal.id) return;
		this.#shown = terminal.id;
		void tick().then(() => document.querySelector(`[data-tile="${CSS.escape(terminal.name)}"]`)?.scrollIntoView({ block: 'nearest' }));
	}

	#tell(text: string) {
		this.#clearNotice();
		this.notice = this.announcement = text;
		this.#noticeTimer = setTimeout(() => this.#clearNotice(), NOTICE_MS);
	}

	#clearNotice() {
		clearTimeout(this.#noticeTimer);
		this.notice = '';
	}
}

export const follow = new Follow();
