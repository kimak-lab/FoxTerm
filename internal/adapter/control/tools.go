package control

import (
	"context"
	"fmt"
	"slices"

	"foxterm/internal/domain/agenttools"
)

// The user can turn off tools. An MCP server then does not offer them, but the app decides: a server can be older than that
// choice, or than the version that has it.

type toolKey struct{}

// WithTool says which tool the calls with the returned context are for.
func WithTool(ctx context.Context, name agenttools.Name) context.Context {
	return context.WithValue(ctx, toolKey{}, name)
}

func toolFrom(ctx context.Context) agenttools.Name {
	name, _ := ctx.Value(toolKey{}).(agenttools.Name)
	return name
}

// noTool are the operations that are not for agents, and the ones that only answer to earlier versions.
var noTool = map[string]bool{"hook": true, "in-child": true, "show": true, "send": true, "wiki-leave": true}

// always are the operations of tools that the user cannot turn off. They decide by themselves who may use them.
var always = map[string]bool{"list-peers": true, "send-message": true}

// toolsOf has the tools that use each operation. For a request that does not name its tool, one of them has to be on.
var toolsOf = map[string][]agenttools.Name{
	"create-project":      {agenttools.CreateProject},
	"create-project-in":   {agenttools.CreateProject},
	"list-projects":       {agenttools.ListProjects},
	"update-project":      {agenttools.UpdateProject},
	"delete-project":      {agenttools.DeleteProject},
	"list-organizations":  {agenttools.ListOrganizations},
	"switch-organization": {agenttools.SwitchOrganization},

	"start":        {agenttools.Start},
	"start-in":     {agenttools.Start},
	"resume":       {agenttools.Resume},
	"rename":       {agenttools.Rename},
	"list":         {agenttools.List},
	"stop":         {agenttools.Stop},
	"show-session": {agenttools.Show},
	"type":         {agenttools.InputPrompt},
	"submit":       {agenttools.Send},
	"prompt":       {agenttools.Run},
	"key":          {agenttools.Key},
	"wait":         {agenttools.Wait, agenttools.WaitAny, agenttools.Run},
	// Many tools end with what is on the screen.
	"screen": {agenttools.Screen, agenttools.Start, agenttools.Resume, agenttools.InputPrompt, agenttools.Send, agenttools.Key,
		agenttools.Run, agenttools.Wait, agenttools.WaitAny},

	"shell-start":    {agenttools.ShellStart},
	"shell-start-in": {agenttools.ShellStart},
	"shell-run":      {agenttools.ShellRun},
	"shell-wait":     {agenttools.ShellScreen},
	"shell-screen":   {agenttools.ShellScreen, agenttools.ShellStart, agenttools.ShellRun},
	"shell-stop":     {agenttools.ShellStop},

	"wiki-search": {agenttools.WikiSearch},
	"wiki-read":   {agenttools.WikiRead},
	"wiki-write":  {agenttools.WikiWrite},

	"remote-list":   {agenttools.RemoteList},
	"remote-start":  {agenttools.RemoteStart},
	"remote-draft":  {agenttools.RemotePrompt, agenttools.RemoteRun},
	"remote-submit": {agenttools.RemoteSend, agenttools.RemoteRun},
	"remote-wait": {agenttools.RemoteWait, agenttools.RemoteWaitAny, agenttools.RemoteStart, agenttools.RemoteSend,
		agenttools.RemoteRun},
	"remote-read": {agenttools.RemoteRead},
	"remote-stop": {agenttools.RemoteStop},
}

// checkTool returns why an operation is refused because of the tool that needs it.
func checkTool(on func(agenttools.Name) bool, op string, name agenttools.Name) error {
	switch {
	case noTool[op], always[op]:
		return nil
	case name != "" && !on(name):
		return ToolOff(name)
	case name == "" && op != "list" && !slices.ContainsFunc(toolsOf[op], on):
		return ToolOff(toolsOf[op][0])
	}
	return nil
}

// ToolOff is what an agent hears about a tool that the user has turned off.
func ToolOff(name agenttools.Name) error {
	return fmt.Errorf("The user has turned off the tool %s in FoxTerm, in Settings > MCP. Tell them, and do not get around it in any other way.", name)
}
