<script lang="ts">
	import FolderPlusIcon from '@lucide/svelte/icons/folder-plus';
	import GridIcon from '@lucide/svelte/icons/layout-grid';
	import PlayIcon from '@lucide/svelte/icons/play';
	import PlusIcon from '@lucide/svelte/icons/plus';
	import TrashIcon from '@lucide/svelte/icons/trash-2';
	import { SessionService } from '../../bindings/ai-cli-interactive';
	import Confirm, { type Question } from '#lib/components/confirm.svelte';
	import NewProject from '#lib/components/new-project.svelte';
	import NewTerminal from '#lib/components/new-terminal.svelte';
	import ProjectSidebar from '#lib/components/project-sidebar.svelte';
	import TerminalGrid from '#lib/components/terminal-grid.svelte';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Empty from '#lib/components/ui/empty/index.js';
	import * as Sidebar from '#lib/components/ui/sidebar/index.js';
	import { errorText, Kind, projects, Status, type Info, type Project } from '#lib/projects.svelte.ts';

	let creatingProject = $state(false);
	let creatingIn = $state.raw<Project>();
	let question = $state.raw<Question>();
	let error = $state('');

	const project = $derived(projects.project);
	const saved = $derived(projects.terminals.filter((t) => t.status === Status.Saved));

	$effect(() => projects.connect());

	async function openAll() {
		error = '';
		const failed = (await Promise.allSettled(saved.map((t) => SessionService.Open(t.id)))).find((r) => r.status === 'rejected');
		if (failed) error = errorText(failed.reason);
	}

	function askClose(t: Info) {
		question = {
			title: `Tutup terminal ${t.name}?`,
			description:
				t.kind === Kind.Shell
					? 'Shell dan program di dalamnya dihentikan.'
					: 'Proses Claude dihentikan. Percakapannya tetap bisa dibuka lagi dengan claude --resume.',
			action: 'Tutup terminal',
			run: () => SessionService.Remove(t.id)
		};
	}

	function askRemove(p: Project) {
		question = {
			title: `Hapus project ${p.name}?`,
			description: 'Semua terminalnya ditutup dan prosesnya dihentikan. Folder dan isinya tidak dihapus.',
			action: 'Hapus project',
			run: () => SessionService.RemoveProject(p.id)
		};
	}
</script>

<Sidebar.Provider class="h-svh">
	<ProjectSidebar onnewproject={() => (creatingProject = true)} onnewterminal={(p) => (creatingIn = p)} />
	<Sidebar.Inset class="min-h-0 min-w-0">
		<header class="flex h-11 shrink-0 items-center gap-2 border-b px-2">
			<Sidebar.Trigger />
			{#if project}
				<h2 class="text-sm font-medium whitespace-nowrap">{project.name}</h2>
				<span class="text-muted-foreground min-w-0 flex-1 truncate text-xs" title={project.path}>{project.path}</span>
				{#if saved.length > 1}
					<Button variant="outline" size="sm" onclick={openAll}><PlayIcon /> Buka semua ({saved.length})</Button>
				{/if}
				{#if projects.terminals.length > 1}
					<Button variant="ghost" size="sm" title="Ratakan menjadi dua kolom" onclick={() => projects.even()}><GridIcon /> <span class="max-lg:sr-only">Rapikan</span></Button>
				{/if}
				<Button size="sm" onclick={() => (creatingIn = project)}><PlusIcon /> <span class="max-lg:sr-only">Terminal baru</span></Button>
				<Button variant="ghost" size="icon-sm" aria-label="Hapus project {project.name}" title="Hapus project" onclick={() => askRemove(project)}>
					<TrashIcon />
				</Button>
			{/if}
		</header>
		{#if error}<p class="text-destructive bg-destructive/10 border-b px-3 py-1.5 text-xs" role="alert">{error}</p>{/if}
		<div class="min-h-0 flex-1">
			{#if projects.terminals.length}
				<TerminalGrid onclose={askClose} />
			{:else}
				<Empty.Root class="h-full">
					<Empty.Header>
						<Empty.Media variant="icon"><FolderPlusIcon /></Empty.Media>
						<Empty.Title>{project ? 'Belum ada terminal' : 'Belum ada project'}</Empty.Title>
						<Empty.Description>
							{project ? 'Buka Claude Code atau shell di folder project ini.' : 'Pilih folder untuk memulai, atau minta agent Anda membuka sesi lewat MCP.'}
						</Empty.Description>
					</Empty.Header>
					<Empty.Content>
						{#if project}
							<Button onclick={() => (creatingIn = project)}>Terminal baru</Button>
						{:else}
							<Button onclick={() => (creatingProject = true)}>Project baru</Button>
						{/if}
					</Empty.Content>
				</Empty.Root>
			{/if}
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>

{#if creatingProject}
	<NewProject
		onclose={() => (creatingProject = false)}
		oncreated={(p) => {
			projects.show(p.id);
			creatingIn = p;
		}}
	/>
{/if}
{#if creatingIn}<NewTerminal project={creatingIn} onclose={() => (creatingIn = undefined)} />{/if}
{#if question}<Confirm {question} onclose={() => (question = undefined)} />{/if}
