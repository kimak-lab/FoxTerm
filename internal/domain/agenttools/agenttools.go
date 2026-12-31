// Package agenttools lists the tools that agents on this computer get over MCP. The user can turn each of them on or off.
package agenttools

import "slices"

// Name is what an agent calls a tool.
type Name string

const (
	CreateProject Name = "create_project"
	ListProjects  Name = "list_projects"
	UpdateProject Name = "update_project"
	DeleteProject Name = "delete_project"

	List   Name = "list"
	Start  Name = "start"
	Resume Name = "resume"
	Rename Name = "rename"
	Stop   Name = "stop"
	Show   Name = "show"

	Run         Name = "run"
	InputPrompt Name = "input_prompt"
	Send        Name = "send"
	Key         Name = "key"

	Wait    Name = "wait"
	WaitAny Name = "wait_any"
	Screen  Name = "screen"

	ListOrganizations  Name = "list_organizations"
	SwitchOrganization Name = "switch_organization"

	RemoteList    Name = "remote_list"
	RemoteStart   Name = "remote_start"
	RemoteRun     Name = "remote_run"
	RemotePrompt  Name = "remote_prompt"
	RemoteSend    Name = "remote_send"
	RemoteWait    Name = "remote_wait"
	RemoteWaitAny Name = "remote_wait_any"
	RemoteRead    Name = "remote_read"
	RemoteStop    Name = "remote_stop"

	ShellStart  Name = "shell_start"
	ShellRun    Name = "shell_run"
	ShellScreen Name = "shell_screen"
	ShellStop   Name = "shell_stop"

	// WikiSearch also lists the pages. These and the ones for messages are the only tools that sessions in FoxTerm get, so none
	// of them may ever open or close a session, press keys, or run something by itself.
	WikiSearch Name = "wiki_search"
	WikiRead   Name = "wiki_read"
	WikiWrite  Name = "wiki_write"

	// Only sessions in FoxTerm get these.
	ListPeers   Name = "list_peers"
	SendMessage Name = "send_message"
)

// Group is what the settings show tools under.
type Group string

const (
	Projects      Group = "projects"
	Sessions      Group = "sessions"
	Prompts       Group = "prompts"
	Reading       Group = "reading"
	Organizations Group = "organizations"
	Computers     Group = "computers"
	// Shells are off until the user turns them on: a command there does not go through the permissions of an AI CLI.
	Shells Group = "shells"
	Wiki   Group = "wiki"
	// Messages are off until the user turns them on: they make another agent work, with the permissions that it has.
	Messages Group = "messages"
)

// Tool is one of them.
type Tool struct {
	Name  Name  `json:"name"`
	Group Group `json:"group"`
	// On is what counts as long as the user has not chosen anything.
	On bool `json:"on"`
}

var all = slices.Concat(
	group(Projects, true, CreateProject, ListProjects, UpdateProject, DeleteProject),
	group(Sessions, true, List, Start, Resume, Rename, Stop, Show),
	group(Prompts, true, Run, InputPrompt, Send, Key),
	group(Reading, true, Wait, WaitAny, Screen),
	group(Organizations, true, ListOrganizations, SwitchOrganization),
	group(Computers, true, RemoteList, RemoteStart, RemoteRun, RemotePrompt, RemoteSend, RemoteWait, RemoteWaitAny, RemoteRead, RemoteStop),
	group(Wiki, true, WikiSearch, WikiRead, WikiWrite),
	group(Messages, false, ListPeers, SendMessage),
	group(Shells, false, ShellStart, ShellRun, ShellScreen, ShellStop),
)

func group(g Group, on bool, names ...Name) (out []Tool) {
	for _, n := range names {
		out = append(out, Tool{n, g, on})
	}
	return out
}

// All returns every tool, in the order of the settings.
func All() []Tool { return slices.Clone(all) }

func find(n Name) (Tool, bool) {
	if i := slices.IndexFunc(all, func(t Tool) bool { return t.Name == n }); i >= 0 {
		return all[i], true
	}
	return Tool{}, false
}

// Known reports whether there is a tool with this name.
func (n Name) Known() bool { _, ok := find(n); return ok }

// InGroup returns the names of the tools of a group.
func InGroup(g Group) (out []Name) {
	for _, t := range all {
		if t.Group == g {
			out = append(out, t.Name)
		}
	}
	return out
}

// Choices are the tools for which the user has chosen something else than the default.
type Choices map[Name]bool

// On reports whether agents may use a tool. A tool that is not known is off.
func (c Choices) On(n Name) bool {
	t, ok := find(n)
	if on, chosen := c[n]; ok && chosen {
		return on
	}
	return t.On
}
