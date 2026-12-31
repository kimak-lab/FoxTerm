package mcpserver

import (
	"encoding/json"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/domain/agenttools"
)

// aboutNotifications matches the names and descriptions of tools for desktop notifications.
var aboutNotifications = regexp.MustCompile(`(?i)notif|(^|[^a-z])(un)?mute`)

// features are the parts of the app that something must not even know about, by the names that their
// packages have in the layers.
var features = map[string][]string{
	"remote access":    {"remote", "access", "devices", "hostkeys"},
	"settings":         {"settings"},
	"notifications":    {"notify", "notices"},
	"files":            {"files"},
	"worktrees":        {"worktree", "worktrees"},
	"shared drafts":    {"shared", "comments"},
	"browser":          {"browser"},
	"language support": {"lsp"},
	"organizations":    {"org", "orgs", "orgserver"},
	"sharing":          {"guests"},
	"the app window":   {"ui"},
}

// feature returns the name of a package of this module without its layer, or "" for another one.
func feature(pkg string) string {
	name, ok := strings.CutPrefix(pkg, "foxterm/internal/")
	if !ok {
		return ""
	}
	first, rest, _ := strings.Cut(name, "/")
	if slices.Contains([]string{"domain", "usecase", "adapter", "infra"}, first) {
		first, _, _ = strings.Cut(rest, "/")
	}
	return first
}

func goList(t *testing.T, args ...string) []string {
	t.Helper()
	out, err := exec.Command("go", append([]string{"list"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return strings.Fields(string(out))
}

// doesNotReach checks that packages do not use one of the features, also not through others.
func doesNotReach(t *testing.T, what string, packages []string, names ...string) {
	t.Helper()
	used, all := goList(t, append([]string{"-deps"}, packages...)...), goList(t, "foxterm/...")
	if !slices.Contains(used, "foxterm/internal/domain/session") {
		t.Fatalf("unexpected list: %s", used)
	}
	for _, name := range names {
		is := func(pkg string) bool { return slices.Contains(features[name], feature(pkg)) }
		// Otherwise a package that was moved or renamed would not be noticed here anymore.
		if !slices.ContainsFunc(all, is) {
			t.Errorf("found no package for %s, so this test does not check it", name)
		}
		for _, pkg := range used {
			if is(pkg) {
				t.Errorf("%s uses %s", what, pkg)
			}
		}
	}
}

// An agent that could turn remote access on, approve a device, or use the terminals of another
// computer like its user could answer its own permission dialogs. So the code that agents reach must
// not even know about any of that. It only knows package delegate, for the sessions that agents opened
// on another computer.
func TestAgentsCannotReachRemoteAccess(t *testing.T) {
	agents := []string{".", "../control"}
	doesNotReach(t, "MCP or the control socket", agents,
		"remote access", "settings",
		// Nor can an agent send a desktop notification, or take away one that asks the user to look.
		"notifications",
		// Nor read the files of a project for the user: an agent has its own tools for files, with
		// its own permissions, and this way would skip them and the covering of secret files.
		"files",
		// Nor make or remove git worktrees, which only the user does.
		"worktrees",
		// Nor read or change the shared drafts, which only people write.
		"shared drafts",
		// Nor choose the browser, which is a program that the app runs, or look at its profiles.
		"browser",
		// Nor turn on language support, which runs programs that can run code of a project.
		"language support",
		// Nor use the servers that the user is signed in to, or sign in to one.
		"organizations",
		// Nor share a project with somebody, or see who is there.
		"sharing",
		// Nor use the window, which has all of that.
		"the app window",
	)
	if slices.Contains(goList(t, append([]string{"-deps"}, agents...)...), "github.com/wailsapp/wails/v3/pkg/services/notifications") {
		t.Error("MCP or the control socket uses the notifications of the desktop")
	}
}

// A device of another computer must not learn or choose what this one runs as its browser, nor turn
// on or use language support.
func TestDevicesCannotReachTheBrowser(t *testing.T) {
	doesNotReach(t, "remote access", []string{"../remote/host"}, "browser", "settings", "language support", "worktrees", "organizations")
}

// aboutBrowser matches the names, descriptions, and arguments of tools for the browser and its profiles.
var aboutBrowser = regexp.MustCompile(`(?i)browser|profile`)

// aboutLanguage matches the names, descriptions, and arguments of tools for language support.
var aboutLanguage = regexp.MustCompile(`(?i)language.?(server|support)|(^|[^a-z])lsp([^a-z]|$)|gopls`)

// aboutPorts matches "port" and "ports" as words, also in names such as add_port, and not "report".
var aboutPorts = regexp.MustCompile(`(?i)(^|[^a-z])ports?([^a-z]|$)|forward`)

// aboutPeople matches the names, descriptions, and arguments of tools that would tell who is connected.
var aboutPeople = regexp.MustCompile(`(?i)presence|(^|[^a-z])(people|is typing|who is)([^a-z]|$)`)

// aboutControl matches the names, descriptions, and arguments of tools that would take or give control of a
// terminal.
var aboutControl = regexp.MustCompile(`(?i)(take|give|keep|ask.?for).?control|control.?(ask|answer)`)

// aboutSharedDraft matches the names, descriptions, and arguments of tools for the drafts that people write
// together.
var aboutSharedDraft = regexp.MustCompile(`(?i)shared.?draft|draft.?(open|push|close|send|ask)`)

// aboutOrganizations matches the names, descriptions, and arguments of tools for the servers of organizations.
var organizationWord = regexp.MustCompile(`(?i)organi[sz]ations?`)

var aboutOrganizations = regexp.MustCompile(`(?i)organi[sz]ation|invit(e|ation)|sign.?in([^a-z]|$)|(^|[^a-z])(log.?in|account|member)s?([^a-z]|$)`)

// aboutComments matches the names, descriptions, and arguments of tools for the comments that people write
// on sessions.
var aboutComments = regexp.MustCompile(`(?i)(^|[^a-z])comments?([^a-z]|$)`)

// An agent must not learn who else is connected, or where they are. Package host has that, which the
// code of agents does not use, see TestAgentsCannotReachRemoteAccess.
func TestNoOperationForRemoteAccess(t *testing.T) {
	_, socket, _ := compatApp(t, testHook(t))
	h := newRemoteHarness(t, &computers{})
	for _, socket := range []string{socket, h.socket} {
		for _, op := range []string{"remote", "remote-access", "settings", "save", "set", "add-device", "approve", "approve-device", "enroll", "confirm", "input", "connect",
			"set-agents", "remote-agents", "remote-confirm", "remote-answer", "remote-input", "remote-key", "remote-add", "remote-approve", "remote-connect", "remote-projects",
			// Ports of another computer are only for the user, in the app window.
			"port", "ports", "add-port", "change-port", "remove-port", "open-port", "close-port", "turn-on-port", "turn-off-port", "forward",
			"remote-port", "remote-ports", "remote-add-port", "remote-change-port", "remote-remove-port", "remote-open-port", "remote-close-port", "remote-forward",
			// Desktop notifications and the choices about them are only for the user.
			"notify", "notification", "notifications", "send-notification", "send-test", "test-notification", "withdraw-notification",
			"save-settings", "set-notifications", "mute", "unmute", "remote-notify", "remote-settings",
			// The files of a project are only shown to the user.
			"files", "list-files", "list-folder", "read-file", "open-file", "show-file", "remote-files", "remote-read-file",
			// The choice of the browser is only for the user.
			"browser", "browsers", "set-browser", "find-browsers",
			// So are its profiles, which hold the logins of the user.
			"profile", "profiles", "list-profiles", "create-profile", "new-profile", "rename-profile", "delete-profile", "set-profile",
			"open-profile", "browser-profiles", "remote-profiles", "remote-create-profile", "remote-delete-profile",
			// And so is opening a page in a browser.
			"open", "open-page", "open-url", "open-browser", "open-default-browser", "remote-open-page", "remote-open-url",
			// Only the user decides, in the app window, which agents may use a profile, or sees who may.
			"grant", "grants", "revoke", "allow", "allow-agents", "set-grant", "list-grants", "agent-access", "set-agent-access",
			"allow-browser", "allow-profile", "browser-access", "profile-access", "set-profile-access", "remote-grant", "remote-allow-profile",
			"remote-agent-access", "remote-set-agent-access",
			// Nor reads or changes the sites that agents may not open.
			"sites", "banned-sites", "list-banned-sites", "ban", "ban-site", "unban", "unban-site", "reset-banned-sites", "set-sites",
			"block-site", "allow-site", "remote-banned-sites", "remote-ban-site", "remote-unban-site",
			// Language support runs programs that can run code of a project, so only the user turns it on.
			"language", "languages", "language-status", "language-support", "allow-language", "turn-on-language", "enable-language",
			"set-language", "lsp", "lsp-allow", "lsp-status", "definition", "hover", "diagnostics", "remote-language", "remote-allow-language",
			// Nor sees which agent uses a browser, or stops it.
			"uses", "browser-uses", "stop-browser", "stop-profile", "remote-browser-uses", "remote-stop-browser",
			// The browser panel shows the pages of a profile, and types into them: only the window has it.
			"panel", "browser-panel", "view", "screencast", "frames", "browser-input", "navigate", "remote-browser-panel",
			// Who is connected and where, and who types, is only for the user.
			"presence", "people", "typing", "set-place", "remote-presence", "remote-people", "agent-presence",
			// So are the drafts that people write together.
			"draft", "shared-draft", "draft-open", "draft-push", "draft-close", "open-draft", "push-draft", "close-draft",
			"remote-draft-open", "remote-draft-push", "agent-draft-open", "agent-draft-push",
			"draft-send", "draft-ask", "send-draft", "ask-to-send", "remote-draft-send", "remote-draft-ask", "agent-draft-send", "agent-draft-ask",
			// And the comments that people write to each other.
			"comment", "comments", "comment-counts", "comment-list", "comment-add", "comment-resolve", "comment-delete",
			"list-comments", "add-comment", "resolve-comment", "delete-comment", "remote-comments", "agent-comment-list", "agent-comment-add",
			// The screen of a computer is only for people: no agent sees it, shares it, or uses its mouse and keyboard.
			"screens", "share-screen", "share-window", "stop-screen", "allow-screen", "set-up-screen", "open-screen", "watch-screen", "screen-status",
			"screen-open", "screen-close", "screen-ack", "screen-pointer", "screen-control", "screen-input", "take-back-screen",
			// The clipboard of the user can have anything in it, such as a password.
			"clipboard", "read-clipboard", "write-clipboard", "copy", "paste", "screen-clip-offer", "screen-clip-open", "screen-clip-refuse",
			"screen-clip-window", "screen-clip-close", "remote-clipboard", "remote-screen-clip-open", "agent-clipboard", "agent-screen-clip-open",
			"remote-screen", "remote-screen-open", "remote-screen-control", "remote-screen-input", "agent-screen", "agent-screen-open", "agent-screen-input",
			// The servers of organizations take the user for whoever signs in: no agent does, or invites anybody.
			"organization", "organizations", "accounts", "sign-in", "signin", "login", "sign-out", "invite", "invitation", "accept", "join",
			"members", "member", "set-role", "remove-member", "claim", "operator", "create-organization", "appoint", "revoke-device",
			"remote-organizations", "remote-sign-in", "remote-invite", "agent-organizations", "agent-sign-in",
			// So is who may type into a terminal.
			"control", "take-control", "control-ask", "control-answer", "ask-control", "answer-control", "give-control", "keep-control",
			"remote-take-control", "remote-control-ask", "remote-control-answer", "agent-take-control", "agent-control-ask", "agent-control-answer"} {
			if code, body := post(t, socket, op, []byte(`{"id":"x","remoteAccess":true}`)); code != 404 {
				t.Errorf("%s: %d %s", op, code, body)
			}
		}
	}

	names := func(s *mcp.ClientSession) (local, remote []string) {
		t.Helper()
		tools, err := s.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools.Tools {
			// Also no tool takes a port as an argument.
			all, err := json.Marshal(tool)
			if err != nil {
				t.Fatal(err)
			}
			if aboutPorts.Match(all) || aboutNotifications.Match(all) || aboutBrowser.Match(all) || aboutLanguage.Match(all) || aboutPeople.Match(all) || aboutControl.Match(all) || aboutSharedDraft.Match(all) || aboutComments.Match(all) || aboutOrganizations.Match(organizationsMayBeChosen(tool.Name, all)) {
				t.Errorf("%s: %s", tool.Name, all)
			}
			text := strings.ToLower(tool.Name + " " + tool.Description)
			if strings.HasPrefix(tool.Name, "remote_") {
				remote = append(remote, tool.Name)
			} else {
				local = append(local, tool.Name)
				if strings.Contains(text, "remote") {
					t.Errorf("%s: %s", tool.Name, tool.Description)
				}
			}
			for _, word := range []string{"device", "approve", "pair"} {
				if strings.Contains(text, word) {
					t.Errorf("%s: %s", tool.Name, tool.Description)
				}
			}
		}
		slices.Sort(remote)
		return local, remote
	}
	local, none := names(connect(t, h.client, false))
	if !slices.Equal(none, []string{"remote_list"}) {
		t.Errorf("without another computer, there is %q", none)
	}
	same, remote := names(h.mcp)
	if !slices.Equal(local, same) || len(local) == 0 {
		t.Errorf("%q and %q", local, same)
	}
	want := []string{"remote_list", "remote_prompt", "remote_read", "remote_run", "remote_send", "remote_start", "remote_stop", "remote_wait", "remote_wait_any"}
	if !slices.Equal(remote, want) {
		t.Errorf("%q", remote)
	}
	// What an agent reads about the shells says nothing of these either.
	if more, _ := names(connectWith(t, h.client, false, false, everyTool)); len(more) != len(local)+len(agenttools.InGroup(agenttools.Shells)) {
		t.Errorf("with shells, there is %q", more)
	}
	// Sessions of FoxTerm have no tools at all.
	if local, remote := names(connectTo(t, h.client, true, true)); len(local)+len(remote) > 0 {
		t.Errorf("a session has %q %q", local, remote)
	}
}

// An agent may choose the organization that the window shows, and see which one a project belongs to. The tools for that may
// say the word, and nothing else about organizations.
func organizationsMayBeChosen(tool string, all []byte) []byte {
	if tool == "list_organizations" || tool == "switch_organization" || tool == "list_projects" {
		return organizationWord.ReplaceAll(all, nil)
	}
	return all
}
