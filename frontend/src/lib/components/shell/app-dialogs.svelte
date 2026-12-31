<script lang="ts">
	import OpenPage from '#lib/components/browser/open-page.svelte';
	import CheckSettings from '#lib/components/checks/check-settings.svelte';
	import Confirm from '#lib/components/common/confirm.svelte';
	import EditorQuestion from '#lib/components/editors/editor-question.svelte';
	import ChangeFolder from '#lib/components/projects/change-folder.svelte';
	import MoveProjects from '#lib/components/projects/move-projects.svelte';
	import NewProject from '#lib/components/projects/new-project.svelte';
	import RenameProject from '#lib/components/projects/rename-project.svelte';
	import AddComputer from '#lib/components/remote/add-computer.svelte';
	import GuestRequest from '#lib/components/organization/guest-request.svelte';
	import ShareProject from '#lib/components/organization/share-project.svelte';
	import OpenPort from '#lib/components/remote/open-port.svelte';
	import Ports from '#lib/components/remote/ports.svelte';
	import UpdateDialog from '#lib/components/shell/update-dialog.svelte';
	import WikiQuestion from '#lib/components/wiki/wiki-question.svelte';
	import NewTerminal from '#lib/components/terminal/new-terminal.svelte';
	import RenameTerminal from '#lib/components/terminal/rename-terminal.svelte';
	import RemoveWorktree from '#lib/components/worktrees/remove-worktree.svelte';
	import Worktrees from '#lib/components/worktrees/worktrees.svelte';
	import { editors } from '#lib/state/editors.svelte.ts';
	import { organizations } from '#lib/state/organizations.svelte.ts';
	import { projects } from '#lib/state/projects.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';
	import { wikiQuestions } from '#lib/state/wiki-questions.svelte.ts';

	const sharedProject = $derived(projects.local.find((p) => p.id === shell.sharing));
	const guestRequest = $derived(organizations.requests.find((r) => r.id === organizations.comparing));
	const portsProject = $derived(projects.list.find((p) => p.id === shell.portsOf));
</script>

{#if shell.creatingProject}
	<NewProject
		computer={shell.creatingProject === 'here' ? undefined : shell.creatingProject}
		onclose={() => (shell.creatingProject = undefined)}
		oncreated={(p) => shell.created(p)}
	/>
{/if}
{#if shell.addingComputer}
	<AddComputer onclose={() => (shell.addingComputer = false)} onadded={() => (shell.settingsOpen = false)} />
{/if}
{#if shell.creatingIn}<NewTerminal project={shell.creatingIn} onclose={() => (shell.creatingIn = undefined)} />{/if}
{#if shell.renaming}<RenameProject project={shell.renaming} onclose={() => (shell.renaming = undefined)} />{/if}
{#if shell.renamingTerminal}<RenameTerminal terminal={shell.renamingTerminal} onclose={() => (shell.renamingTerminal = undefined)} />{/if}
{#if shell.relocating}<ChangeFolder project={shell.relocating} onclose={() => (shell.relocating = undefined)} />{/if}
{#if shell.movingProjects}<MoveProjects first={shell.movingProjects.first} onclose={() => (shell.movingProjects = undefined)} />{/if}
{#if shell.worktreesOf}
	<Worktrees
		project={shell.worktreesOf}
		onclose={() => (shell.worktreesOf = undefined)}
		onremove={(id) => {
			shell.worktreesOf = undefined;
			shell.removingWorktree = id;
		}}
	/>
{/if}
{#if shell.checkOf}<CheckSettings project={shell.checkOf} onclose={() => (shell.checkOf = undefined)} />{/if}
{#if shell.removingWorktree}<RemoveWorktree id={shell.removingWorktree} onclose={() => (shell.removingWorktree = undefined)} />{/if}
{#if sharedProject}{#key sharedProject.id}<ShareProject project={sharedProject} onclose={() => (shell.sharing = undefined)} />{/key}{/if}
{#if guestRequest}<GuestRequest request={guestRequest} onclose={() => (organizations.comparing = '')} />{/if}
{#if wikiQuestions.current}{#key wikiQuestions.current.id}<WikiQuestion question={wikiQuestions.current} onclose={() => (wikiQuestions.reviewing = '')} />{/key}{/if}
{#if portsProject}<Ports project={portsProject} onclose={() => (shell.portsOf = undefined)} />{/if}
{#if shell.pageOf}<OpenPage project={shell.pageOf} onclose={() => (shell.pageOf = undefined)} />{/if}
{#if shell.portLink}<OpenPort {...shell.portLink} onclose={() => (shell.portLink = undefined)} />{/if}
{#if shell.updating}<UpdateDialog update={shell.updating} onclose={() => (shell.updating = undefined)} />{/if}
{#each editors.questions.slice(0, 1) as q (q.id)}<EditorQuestion question={q} />{/each}
{#if shell.question}<Confirm question={shell.question} onclose={() => (shell.question = undefined)} />{/if}
