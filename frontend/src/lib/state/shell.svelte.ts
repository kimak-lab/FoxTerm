import { flushSync, tick } from 'svelte';
import type { Place } from '#lib/domain/order.ts';
import type { Question } from '#lib/domain/question.ts';
import type { LoopbackLink } from '#lib/domain/links.ts';
import { errorText } from '#lib/domain/errors.ts';
import { openTarget, type Target } from '#lib/domain/open.ts';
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
	copyPath: (p: Project) => void;
	/** Lets other members of an organization watch a project of this computer. */
	share: (p: Project) => void;
	/** Lets a project of this computer belong to another organization, or to none. */
	moveTo: (p: Project, to: Membership | undefined) => void;
	remove: (p: Project) => void;
}

/** What is open around the terminals: the settings, the panels, and the dialogs. */
class Shell {
	settingsOpen = $state(false);
	/** The computer to create a project on, "here" for this one. */
	creatingProject = $state.raw<Computer | 'here'>();
	addingComputer = $state(false);
	creatingIn = $state.raw<Project>();
	renaming = $state.raw<Project>();
	relocating = $state.raw<Project>();
	/** The project whose worktrees are listed. */
	worktreesOf = $state.raw<Project>();
	/** The worktree that the user is asked about removing. */
	removingWorktree = $state<string>();
	/** The project of this computer that the user shares with others. */
	sharing = $state<string>();
	/** The project of another computer whose ports are shown. */
	portsOf = $state<string>();
	/** The project that a page is opened from. */
	pageOf = $state.raw<Project>();
	/** A clicked link to a port of another computer, in one of its terminals. */
	portLink = $state.raw<{ terminalId: string; link: LoopbackLink }>();
	question = $state.raw<Question>();
	updating = $state.raw<Update>();
	error = $state('');
	/** The buttons of the header that get the focus back. */
	filesButton = $state<HTMLButtonElement | null>(null);
	pageButton = $state<HTMLButtonElement | null>(null);
	previewButton = $state<HTMLButtonElement | null>(null);
	peopleButton = $state<HTMLButtonElement | null>(null);

	/** Not for what somebody else shares: only their terminals are. */
	files = $derived(projects.project && !projects.owner ? filesPanel.of(projects.project) : undefined);
	browserOpen = $derived(browserPanel.open && !projects.owner);
	/** Whether the files panel is over the terminals. */
	filesCover = $derived(!!this.files?.open && this.files.maximized);
	/** Whether the files panel or the browser panel is over the terminals. */
	covered = $derived(this.filesCover || (this.browserOpen && browserPanel.maximized));

	/** The user has clicked a notification. */
	async openNotified(target: Target) {
		follow.stop();
		const t = openTarget<Info>(target, {
			projects: projects.list,
			closeSettings: () => (this.settingsOpen = false),
			show: (id) => {
				projects.reveal(id);
				projects.show(id);
			},
			select: (t) => {
				projects.reveal(t.projectId);
				projects.select(t);
			}
		});
		if (!t) return;
		// As in the sidebar, or what is typed next would still go to the terminal that had the focus.
		focusTerminal(t.id);
		// A grid with many rows scrolls, and focusing does not.
		await tick();
		document.querySelector(`[data-tile="${CSS.escape(t.name)}"]`)?.scrollIntoView({ block: 'nearest' });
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
		const t = projects.current;
		if (t && t.status !== Status.Saved) focusTerminal(t.id);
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
	async moveTo(p: Project, to: Membership | undefined) {
		await this.attempt(async () => {
			const losing = await organizations.losing(p.id, to);
			if (!losing.length) return organizations.moveProject(p.id, to);
			this.question = {
				title: `Move ${p.name} to ${to ? labelOf(to, organizations.memberships) : 'no organization'}?`,
				description: 'It stops being shared with these people and groups at once. What they have already seen or copied cannot be taken back.',
				details: [{ label: 'Shared with', names: losing.slice(0, 5).map((s) => (s.group ? `${s.name} (group)` : s.name)), count: losing.length }],
				action: 'Move and stop sharing',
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
			const results = await Promise.allSettled(savedTerminals(p).map((t) => SessionService.Open(t.id)));
			const failed = results.find((r) => r.status === 'rejected');
			if (failed) throw failed.reason;
		});
	}

	/** A link in a terminal of somebody else, who decides what it looks like. */
	askLink(url: string, open: () => Promise<unknown>) {
		this.question = { title: 'Open this link?', description: url, action: 'Open link', run: open };
	}

	askTrust(c: TeamComputer) {
		this.question = {
			title: `Trust the new key of ${c.name}?`,
			description: `Only continue if ${c.person} has told you, outside of FoxTerm, that they have set up this computer again. Otherwise, somebody else may show you their terminals as those of ${c.person}.`,
			action: 'Trust this computer',
			run: () => OrganizationsService.TrustComputer(c.id)
		};
	}

	askRemoveComputer(c: Computer) {
		this.question = {
			title: `Remove computer ${c.name}?`,
			description: `Its terminals keep running there. To take back the approval as well, remove this computer in Settings > Remote access on ${c.name}.`,
			action: 'Remove computer',
			run: () => projects.removeComputer(c.id)
		};
	}

	askClose(t: Info) {
		// Only worktrees of this computer can be removed from here.
		const worktree = projects.computerOf(t.id) ? undefined : t.worktree?.id;
		this.question = {
			title: `Close terminal ${t.name}${projects.on(t.id)}?`,
			description:
				t.kind === Kind.Shell
					? 'The shell and the programs in it will be stopped.'
					: `The ${agentLabel(t)} process will be stopped. You can still reopen the conversation with ${agents[t.kind]?.resume}.`,
			action: 'Close terminal',
			option: worktree ? 'Then ask about removing its worktree' : undefined,
			run: async (remove) => {
				await SessionService.Remove(t.id);
				if (remove) this.removingWorktree = worktree;
			}
		};
	}

	askRemove(p: Project) {
		this.question = {
			title: `Remove project ${p.name}${projects.on(p.id)}?`,
			description: 'All its terminals will be closed and their processes stopped. The folder and its contents are not deleted.',
			action: 'Remove project',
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
		openFolder: (p) => this.attempt(() => SessionService.OpenProjectFolder(p.id)),
		copyPath: (p) => this.attempt(() => Clipboard.SetText(p.path)),
		share: (p) => (this.sharing = p.id),
		moveTo: (p, to) => this.moveTo(p, to),
		remove: (p) => this.askRemove(p)
	};
}

export const shell = new Shell();
