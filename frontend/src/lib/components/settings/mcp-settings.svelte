<script lang="ts">
	import { AgentToolGroup, AgentToolName } from '#lib/infra/backend.ts';
	import { Button } from '#lib/components/ui/button/index.js';
	import * as Field from '#lib/components/ui/field/index.js';
	import { Switch } from '#lib/components/ui/switch/index.js';
	import { choose, countOn, grouped, toolOn } from '#lib/domain/agent-tools.ts';
	import { errorText } from '#lib/domain/errors.ts';
	import { t, type Key } from '#lib/domain/i18n/index.ts';
	import type { AgentTool, Settings } from '#lib/domain/types.ts';
	import { settings } from '#lib/state/settings.svelte.ts';
	import { shell } from '#lib/state/shell.svelte.ts';

	const groups: Record<Exclude<AgentToolGroup, AgentToolGroup.$zero>, Key> = {
		[AgentToolGroup.Projects]: 'Projects',
		[AgentToolGroup.Sessions]: 'Sessions',
		[AgentToolGroup.Prompts]: 'Prompts and keys',
		[AgentToolGroup.Reading]: 'Waiting and reading',
		[AgentToolGroup.Organizations]: 'Organizations',
		[AgentToolGroup.Computers]: 'Other computers',
		[AgentToolGroup.Wiki]: 'Wiki',
		[AgentToolGroup.Messages]: 'Messages between agents',
		[AgentToolGroup.Shells]: 'Shells|tools'
	};
	// The names stay as they are: agents and their logs use them too.
	const texts: Record<Exclude<AgentToolName, AgentToolName.$zero>, Key> = {
		[AgentToolName.CreateProject]: 'Adds a folder as a project.',
		[AgentToolName.ListProjects]: 'Lists your projects and their folders.',
		[AgentToolName.UpdateProject]: 'Changes the name or the folder of a project.',
		[AgentToolName.DeleteProject]: 'Removes a project that has no terminals.',
		[AgentToolName.List]: 'Lists the sessions with their status.',
		[AgentToolName.Start]: 'Opens a new Claude Code or Codex session.',
		[AgentToolName.Resume]: 'Opens a saved or ended session again.',
		[AgentToolName.Rename]: 'Gives a session another name.',
		[AgentToolName.Stop]: 'Closes a session.',
		[AgentToolName.Show]: 'Shows a session in this window. You are asked first while you are typing.',
		[AgentToolName.Run]: 'Sends a prompt and waits for the answer.',
		[AgentToolName.InputPrompt]: 'Types a prompt without sending it.',
		[AgentToolName.Send]: 'Sends what was typed.',
		[AgentToolName.Key]: 'Presses keys, such as Escape to interrupt.',
		[AgentToolName.Wait]: 'Waits for a session and reads its last answer.',
		[AgentToolName.WaitAny]: 'Waits for the first of several sessions.',
		[AgentToolName.Screen]: 'Reads what a session shows.',
		[AgentToolName.ListOrganizations]: 'Lists the names of your organizations.',
		[AgentToolName.SwitchOrganization]: 'Changes which organization the window shows.',
		[AgentToolName.RemoteList]: 'Lists your other computers and what agents may use there.',
		[AgentToolName.RemoteStart]: 'Opens a session on another computer.',
		[AgentToolName.RemoteRun]: 'Sends a prompt there and waits for the answer.',
		[AgentToolName.RemotePrompt]: 'Writes a prompt there without sending it.',
		[AgentToolName.RemoteSend]: 'Sends the prompt that was written there.',
		[AgentToolName.RemoteWait]: 'Waits for a session there and reads its last answer.',
		[AgentToolName.RemoteWaitAny]: 'Waits for the first of several sessions there.',
		[AgentToolName.RemoteRead]: 'Reads what a session there shows.',
		[AgentToolName.RemoteStop]: 'Closes a session that was opened from here.',
		[AgentToolName.WikiSearch]: 'Lists the pages of the wiki, or searches them.',
		[AgentToolName.WikiRead]: 'Reads a page. It goes to the company that runs the model of the agent.',
		[AgentToolName.WikiWrite]: 'Proposes a new page or a change. You see it and decide, each time.',
		[AgentToolName.ListPeers]: 'Lists the other open sessions of the project.',
		[AgentToolName.SendMessage]: 'Sends a message to one of them. Its agent then works on it, with the permissions that it has.',
		[AgentToolName.ShellStart]: 'Opens a shell of its own. Your shells stay out of reach.',
		[AgentToolName.ShellRun]: 'Runs one command. You see it and decide, each time.',
		[AgentToolName.ShellScreen]: 'Reads what a shell shows that an agent opened.',
		[AgentToolName.ShellStop]: 'Closes a shell that an agent opened.'
	};

	const current = $derived(settings.current);
	const chosen = $derived(Object.keys(current.agentTools ?? {}).length);
	let error = $state('');

	async function save(change: (s: Settings) => Partial<Settings>) {
		error = '';
		try {
			await settings.save(change);
		} catch (e) {
			error = errorText(e);
		}
	}

	function turn(tools: AgentTool[], on: boolean) {
		const change = () => save((s) => ({ agentTools: choose(s.agentTools, tools, on) }));
		const shells = settings.agentTools.filter((tool) => tool.group === AgentToolGroup.Shells);
		if (!on || tools[0]?.group !== AgentToolGroup.Shells || countOn(current.agentTools, shells)) return change();
		shell.question = {
			title: t('Let agents use shells?'),
			description: t(
				'A command in a shell runs with your account, and the permissions of the AI CLI do not apply to it. FoxTerm shows you each command and asks you first, also if confirming is off. Read all of it before you agree. Agents can read everything in the shells that they open, so do not type secrets there.'
			),
			action: t('Turn on'),
			run: change
		};
	}
</script>

{#if error}<p class="text-destructive bg-destructive/10 rounded-lg px-3 py-2 text-sm wrap-anywhere" role="alert">{error}</p>{/if}

<Field.Set>
	<Field.Legend>{t('Agent access')}</Field.Legend>
	<Field.Description>{t('What agents may do in your terminals over MCP. They cannot change this themselves.')}</Field.Description>
	<Field.Group>
		<Field.Field orientation="horizontal">
			<Field.Content>
				<Field.Label for="confirm-send">{t('Confirm before sending')}</Field.Label>
				<Field.Description>
					{t('Ask you before an agent submits a prompt or command. If this is off, it is sent right away. Permission dialogs are always yours to answer. This is not for agents on your other computers: you choose what they may do in Remote access.')}
				</Field.Description>
			</Field.Content>
			<Switch id="confirm-send" bind:checked={() => current.confirmSend, (confirmSend) => save(() => ({ confirmSend }))} />
		</Field.Field>
	</Field.Group>
</Field.Set>

<Field.Set>
	<div class="flex items-start gap-3">
		<div class="grid flex-1 gap-1">
			<Field.Legend class="mb-0">{t('Tools')}</Field.Legend>
			<Field.Description>
				{t('What agents on this computer can call. A tool that is off is refused at once, also for agents that are connected already. Some AI CLIs only show a change in their list after you reconnect the MCP server.')}
			</Field.Description>
		</div>
		<Button variant="outline" size="sm" disabled={!chosen} onclick={() => save(() => ({ agentTools: {} }))}>{t('Reset to defaults')}</Button>
	</div>
	{#each grouped(settings.agentTools) as [group, tools] (group)}
		{const label = $derived(group ? t(groups[group]) : '')}
		{const on = $derived(countOn(current.agentTools, tools))}
		<section class="rounded-lg border" aria-label={label}>
			<div class="bg-muted/50 flex items-center gap-3 rounded-t-lg border-b px-3 py-2">
				<h3 class="flex-1 text-sm font-medium">{label}</h3>
				<span class="text-muted-foreground text-xs">{t('{on} of {count} on', { on, count: tools.length })}</span>
				<Switch aria-label={t('All tools in {group}', { group: label })} bind:checked={() => on === tools.length, (all) => turn(tools, all)} />
			</div>
			<ul class="divide-y">
				{#each tools as tool (tool.name)}
					<li class="flex items-center gap-3 px-3 py-2">
						<label for="tool-{tool.name}" class="min-w-0 flex-1">
							<code class="font-mono text-xs font-medium">{tool.name}</code>
							<span class="text-muted-foreground block text-xs">{tool.name ? t(texts[tool.name]) : ''}</span>
						</label>
						<Switch id="tool-{tool.name}" size="sm" bind:checked={() => toolOn(current.agentTools, tool), (one) => turn([tool], one)} />
					</li>
				{/each}
			</ul>
		</section>
	{/each}
	<p class="text-muted-foreground text-sm">{t('Sessions inside FoxTerm only get the tools for the wiki and for messages, so that they cannot open sessions endlessly. Only they get the ones for messages. An agent only reaches the wiki of the organization that its project belongs to.')}</p>
</Field.Set>
