import { flushSync, tick } from 'svelte';
import type { Place } from '#lib/domain/order.ts';
import type { Question } from '#lib/domain/question.ts';
import type { LoopbackLink } from '#lib/domain/links.ts';
import { errorText } from '#lib/domain/errors.ts';
import { mayShow, openTarget, type AgentShow, type Target } from '#lib/domain/open.ts';
import { labelOf, type Place as OrganizationPlace } from '#lib/domain/focus.ts';
import type { Computer, Info, Membership, Project, TeamComputer, Update } from '#lib/domain/types.ts';
import { Kind, OrganizationsService, SessionService, Status } from '#lib/infra/backend.ts';
import { Clipboard } from '#lib/infra/desktop.ts';
import { browserPanel } from '#lib/state/browser-panel.svelte.ts';
import { browserUses, type TerminalUse } from '#lib/state/browser-uses.svelte.ts';
import { filesPanel } from '#lib/state/files.svelte.ts';
import { follow } from '#lib/state/follow.svelte.ts';
import { agentLabel, agents, savedTerminals } from '#lib/state/labels.ts';
import { organizations } from '#lib/state/organizations.svelte.ts';
import { projects } from '#lib/state/projects.svelte.ts';
import { settings } from '#lib/state/settings.svelte.ts';
import { focusTerminal } from '#lib/state/terminal.ts';
import { updates } from '#lib/state/update.svelte.ts';
import { t } from '#lib/domain/i18n/index.ts';

/** What can be done with any project, not only the one on display. */
export interface ProjectActions {
	newTerminal: (p: Project) => void;
	openAll: (p: Project) => void;
	move: (p: Project, to: Place) => void;
	/** Turns the notifications of a project off or on again. */
	mute: (p: Project, on: boolean) => void;
	rename: (p: Project) => void;
	changeFolder: (p: Project) => void;
	openFolder: (p: Project) => void;
	/** Shows the git worktrees of a project of this computer. */
	worktrees: (p: Project) => void;
	/** Sets the command that checks the work in a project of this computer. */
	check: (p: Project) => void;
	copyPath: (p: Project) => void;
	/** Lets other members of an organization watch a project of this computer. */
	share: (p: Project) => void;
	/** Lets a project of this computer belong to another organization, or to none. */
	moveTo: (p: Project, to: Membership) => void;
	/** Lets several projects of this computer move at once. This one is chosen already. */
	moveSeveral: (p: Project) => void;
	remove: (p: Project) => void;
}

/** What is open around the terminals: the settings, the panels, and the dialogs. */
class Shell {
	/** What is shown instead of the terminals. */
	#page = $state<'settings' | 'wiki' | 'board' | 'bots'>();
	/** Whether the user looks at something else than the terminals, which keep running. */
	away = $derived(this.#page !== undefined);
	/** The computer to create a project on, "here" for this one. */
	creatingProject = $state.raw<Computer | 'here'>();
	addingComputer = $state(false);
	creatingIn = $state.raw<Project>();
	renaming = $state.raw<Project>();
	relocating = $state.raw<Project>();
	/** The terminal of this computer that gets another name. */
	renamingTerminal = $state.raw<Info>();
	/** The project whose worktrees are listed. */
	worktreesOf = $state.raw<Project>();
	/** The project whose check the user sets. */
	checkOf = $state.raw<Project>();
	/** The worktree that the user is asked about removing. */
	removingWorktree = $state<string>();
	/** The project of this computer that the user shares with others. */
	sharing = $state<string>();
	/** Set while the user chooses projects to move to another organization. first is chosen already. */
	movingProjects = $state.raw<{ first?: string }>();
	/** The project of another computer whose ports are shown. */
	portsOf = $state<string>();
	/** The project that a page is opened from. */
	pageOf = $state.raw<Project>();
	/** A clicked link to a port of another computer, in one of its terminals. */
	portLink = $state.raw<{ terminalId: string; link: LoopbackLink }>();
	question = $state.raw<Question>();
	/** The session that an agent wants to show while the user is busy. */
	offered = $state.raw<AgentShow>();
	/** The terminal that an agent has just pointed at, by ID. */
	pointed = $state<string>();
	#key = 0;
	#pointing: ReturnType<typeof setTimeout> | undefined;
	updating = $state.raw<Update>();
	error = $state('');
	/** The buttons of the header that get the focus back. */
	filesButton = $state<HTMLButtonElement | null>(null);
	pageButton = $state<HTMLButtonElement | null>(null);
	previewButton = $state<HTMLButtonElement | null>(null);
	peopleButton = $state<HTMLButtonElement | null>(null);

	get settingsOpen() {
		return this.#page === 'settings';
	}

	/** Closing it also closes the wiki, the boards, and the bots: all go back to the terminals. */
	set settingsOpen(open: boolean) {
		this.#page = open ? 'settings' : undefined;
	}

	get wikiOpen() {
		return this.#page === 'wiki';
	}

	set wikiOpen(open: boolean) {
		this.#page = open ? 'wiki' : undefined;
	}

	get boardOpen() {
		return this.#page === 'board';
	}

	set boardOpen(open: boolean) {
		this.#page = open ? 'board' : undefined;
	}

	get botsOpen() {
		return this.#page === 'bots';
	}

	set botsOpen(open: boolean) {
		this.#page = open ? 'bots' : undefined;
	}

	/** Not for what somebody else shares: only their terminals are. */
	files = $derived(projects.project && !projects.owner ? filesPanel.of(projects.project) : undefined);
	browserOpen = $derived(browserPanel.open && !projects.owner);
	/** Whether the files panel is over the terminals. */
	filesCover = $derived(!!this.files?.open && this.files.maximized);
	/** Whether the files panel or the browser panel is over the terminals. */
	covered = $derived(this.filesCover || (this.browserOpen && browserPanel.maximized));

	/** Follows when the user presses a key anywhere. Returns a function that stops it. */
	watchKeys() {
		const pressed = () => (this.#key = Date.now());
		addEventListener('keydown', pressed, true);
		return () => removeEventListener('keydown', pressed, true);
	}

	/** An agent wants to show a session. Typing never moves there by itself. */
	async agentShows(show: AgentShow) {
		const find = () => projects.local.find((p) => p.id === show.projectId)?.terminals?.find((x) => x.name === show.name);
		// The page can hear of a session that has just been opened a moment later.
		for (let i = 0; i < 10 && !find(); i++) await new Promise((done) => setTimeout(done, 200));
		const info = find();
		if (!info) return;
		const dialogOpen = !!document.querySelector('[role=dialog], [role=alertdialog]');
		if (!mayShow({ now: Date.now(), key: this.#key, away: this.away, dialogOpen, following: follow.active })) {
			this.offered = show;
			return;
		}
		this.offered = undefined;
		const covered = projects.maximized && projects.maximized.id !== info.id;
		if (info.projectId !== projects.project?.id || show.maximize || covered || this.covered) {
			// What had the focus can be hidden now, and must not get what the user types next.
			if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
			this.uncover();
			projects.reveal(info.projectId);
			projects.select(info);
			if (show.maximize) projects.maximize(info.name);
		}
		clearTimeout(this.#pointing);
		this.pointed = info.id;
		this.#pointing = setTimeout(() => (this.pointed = undefined), 2500);
		await tick();
		document.querySelector(`[data-tile="${CSS.escape(info.name)}"]`)?.scrollIntoView({ block: 'nearest' });
	}

	/** The user agrees to look at the session that an agent wanted to show. */
	async showOffered() {
		const show = this.offered;
		this.offered = undefined;
		if (!show) return;
		await this.openNotified(show);
		if (show.maximize && projects.current?.name === show.name) projects.maximize(show.name);
	}

	/** The user has clicked a notification. */
	async openNotified(target: Target) {
		follow.stop();
		const terminal = openTarget<Info>(target, {
			projects: projects.list,
			closeSettings: () => (this.settingsOpen = false),
			show: (id) => {
				projects.reveal(id);
				projects.show(id);
			},
			select: (info) => {
				projects.reveal(info.projectId);
				projects.select(info);
			}
		});
		if (!terminal) return;
		// As in the sidebar, or what is typed next would still go to the terminal that had the focus.
		focusTerminal(terminal.id);
		// A grid with many rows scrolls, and focusing does not.
		await tick();
		document.querySelector(`[data-tile="${CSS.escape(terminal.name)}"]`)?.scrollIntoView({ block: 'nearest' });
	}

	async toggleFiles() {
		if (!this.files) return;
		if (!this.files.open) {
			// It would open under the browser panel.
			browserPanel.maximized = false;
			this.files.wantsFocus = true;
			this.files.open = true;
			return;
		}
		this.files.open = this.files.maximized = false;
		await tick();
		// Back to the terminal, or to the button if there is none to type in.
		const current = projects.current;
		if (current && current.status !== Status.Saved) focusTerminal(current.id);
		else this.filesButton?.focus();
	}

	async toggleBrowser() {
		if (!browserPanel.open) {
			if (this.files) this.files.maximized = false;
			browserPanel.start();
			return;
		}
		browserPanel.close();
		await tick();
		// The close button of the panel is gone, and the button in the header is not there without a project.
		this.previewButton?.focus();
	}

	async stopBrowser(use: TerminalUse) {
		await browserUses.stop(use);
		// The button goes away with the use.
		this.pageButton?.focus();
	}

	newProject(on?: Computer) {
		this.settingsOpen = false;
		this.creatingProject = on ?? 'here';
	}

	/** A new project of this computer belongs to the organization that the user looks at. */
	async created(p: Project) {
		projects.show(p.id);
		this.creatingIn = p;
		const to: OrganizationPlace | undefined = organizations.focus;
		if (to && !projects.computerOf(p.id)) await this.attempt(() => organizations.moveProject(p.id, to));
	}

	/** Moving a project ends what is shared of it, so the user hears that first. */
	async moveTo(p: Project, to: Membership) {
		await this.attempt(async () => {
			const losing = await organizations.losing(p.id, to);
			if (!losing.length) return organizations.moveProject(p.id, to);
			this.question = {
				title: t('Move {project} to {organization}?', { project: p.name, organization: labelOf(to, organizations.memberships) }),
				description: t('It stops being shared with these people and groups at once. What they have already seen or copied cannot be taken back.'),
				details: [{ label: t('Shared with'), names: losing.slice(0, 5).map((s) => (s.group ? t('{name} (group)', { name: s.name }) : s.name)), count: losing.length }],
				action: t('Move and stop sharing'),
				run: () => organizations.moveProject(p.id, to)
			};
		});
	}

	newTerminal(p: Project) {
		this.settingsOpen = false;
		this.creatingIn = p;
	}

	update() {
		this.updating = updates.available ?? undefined;
	}

	/** For actions without a dialog to show an error in. */
	async attempt(action: () => Promise<unknown>) {
		this.error = '';
		try {
			await action();
		} catch (e) {
			this.error = errorText(e);
		}
	}

	async openAll(p: Project) {
		this.settingsOpen = false;
		projects.show(p.id);
		await this.attempt(async () => {
			const results = await Promise.allSettled(savedTerminals(p).map((info) => SessionService.Open(info.id)));
			const failed = results.find((r) => r.status === 'rejected');
			if (failed) throw failed.reason;
		});
	}

	/** Opens a saved or ended terminal again. */
	async openTerminal(info: Info) {
		this.settingsOpen = false;
		await this.attempt(async () => {
			const next = await SessionService.Open(info.id);
			projects.select(next);
			focusTerminal(next.id);
		});
	}

	/** Puts a terminal over the grid of its project, or back into it. */
	maximize(info: Info) {
		this.settingsOpen = false;
		const maximized = projects.maximized?.id === info.id;
		projects.select(info);
		projects.maximize(maximized ? undefined : info.name);
	}

	copy(text: string) {
		return this.attempt(() => Clipboard.SetText(text));
	}

	/** A link in a terminal of somebody else, who decides what it looks like. */
	askLink(url: string, open: () => Promise<unknown>) {
		this.question = { title: t('Open this link?'), description: url, action: t('Open link'), run: open };
	}

	askTrust(c: TeamComputer) {
		this.question = {
			title: t('Trust the new key of {computer}?', { computer: c.name }),
			description: t(
				'Only continue if {person} has told you, outside of FoxTerm, that they have set up this computer again. Otherwise, somebody else may show you their terminals as those of {person}.',
				{ person: c.person }
			),
			action: t('Trust this computer'),
			run: () => OrganizationsService.TrustComputer(c.id)
		};
	}

	askRemoveComputer(c: Computer) {
		this.question = {
			title: t('Remove computer {computer}?', { computer: c.name }),
			description: t('Its terminals keep running there. To take back the approval as well, remove this computer in Settings > Remote access on {computer}.', { computer: c.name }),
			action: t('Remove computer'),
			run: () => projects.removeComputer(c.id)
		};
	}

	askClose(info: Info) {
		// Only worktrees of this computer can be removed from here.
		const computer = projects.computerOf(info.id)?.name;
		const worktree = computer !== undefined ? undefined : info.worktree?.id;
		this.question = {
			title: computer !== undefined ? t('Close terminal {name} on {computer}?', { name: info.name, computer }) : t('Close terminal {name}?', { name: info.name }),
			description:
				info.kind === Kind.Shell
					? t('The shell and the programs in it will be stopped.')
					: t('The {agent} process will be stopped. You can still reopen the conversation with {command}.', { agent: agentLabel(info), command: agents[info.kind]?.resume ?? '' }),
			action: t('Close terminal'),
			option: worktree ? t('Then ask about removing its worktree') : undefined,
			run: async (remove) => {
				await SessionService.Remove(info.id);
				if (remove) this.removingWorktree = worktree;
			}
		};
	}

	askRemove(p: Project) {
		const computer = projects.computerOf(p.id)?.name;
		this.question = {
			title: computer !== undefined ? t('Remove project {project} on {computer}?', { project: p.name, computer }) : t('Remove project {project}?', { project: p.name }),
			description: t('All its terminals will be closed and their processes stopped. The folder and its contents are not deleted.'),
			action: t('Remove project'),
			run: () => SessionService.RemoveProject(p.id)
		};
	}

	/** Takes the panels off the terminals. What asks for a terminal, such as the sidebar, gets it back this way. */
	uncover() {
		if (!this.covered) return;
		if (this.files) this.files.maximized = false;
		browserPanel.maximized = false;
		flushSync();
	}

	/** What the menu of a project does. */
	readonly actions: ProjectActions = {
		newTerminal: (p) => this.newTerminal(p),
		openAll: (p) => this.openAll(p),
		move: (p, to) => this.attempt(() => projects.move(p.id, to)),
		mute: (p, on) => this.attempt(() => settings.mute(p, on)),
		rename: (p) => (this.renaming = p),
		changeFolder: (p) => (this.relocating = p),
		worktrees: (p) => (this.worktreesOf = p),
		check: (p) => (this.checkOf = p),
		openFolder: (p) => this.attempt(() => SessionService.OpenProjectFolder(p.id)),
		copyPath: (p) => this.copy(p.path),
		share: (p) => (this.sharing = p.id),
		moveTo: (p, to) => this.moveTo(p, to),
		moveSeveral: (p) => (this.movingProjects = { first: p.id }),
		remove: (p) => this.askRemove(p)
	};
}

export const shell = new Shell();
