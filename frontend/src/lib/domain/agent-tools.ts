import type { AgentTool, AgentToolName, Settings } from './types.ts';

// The tools that agents on this computer get over MCP. The app refuses the ones that are off, see domain/agenttools.

type Choices = Settings['agentTools'];

/** Whether agents may use a tool. */
export const toolOn = (choices: Choices, tool: AgentTool) => choices?.[tool.name] ?? tool.on;

export const countOn = (choices: Choices, tools: readonly AgentTool[]) => tools.filter((tool) => toolOn(choices, tool)).length;

/** The choices after tools are turned on or off. A tool that then has its default is not among them, so that it follows a later version. */
export function choose(choices: Choices, tools: readonly AgentTool[], on: boolean): Partial<Record<AgentToolName, boolean>> {
	const next = { ...choices };
	for (const tool of tools) {
		if (tool.on === on) delete next[tool.name];
		else next[tool.name] = on;
	}
	return next;
}

/** The tools of each group, in the order that the app gives them. */
export const grouped = (tools: readonly AgentTool[]) => Map.groupBy(tools, (tool) => tool.group);
