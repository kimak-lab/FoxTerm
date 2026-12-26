package browser

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
)

// An agent can read the token of its own session, and then talk to the bridge without
// chrome-devtools-mcp. So the bridge does not pass on the protocol as it is. It only lets through the
// commands that chrome-devtools-mcp needs, checks those that reach files, addresses, or other sites,
// and writes every message anew, so that the browser reads exactly what has been checked.

// Sites is the list of the sites that the user does not let agents open. Without one, agents can open
// every website.
type Sites interface {
	// Refuses reports whether agents may not open the address, which is one of http or https.
	Refuses(address *url.URL) bool
	// Arguments returns what a browser has to be started with so that it refuses these sites itself,
	// also for what a page does without the agent. proxy is a host and port where every request is
	// refused.
	Arguments(proxy string) []string
}

// methods are the commands of the protocol that agents can use: those that the pinned version of
// chrome-devtools-mcp sends, without the ones that lead out of the browser or around the checks. Every
// other command is refused, also one that a later version of the browser adds.
//
// Left out on purpose, among others: Browser.close and Browser.grantPermissions, *.setDownloadBehavior,
// Storage.getCookies and Network.getCookies (cookies of every site), Fetch.* (answers in the name of any
// website), Target.getDevToolsTarget and Target.openDevTools (pages with more rights), WebMCP.* (tools
// that a page defines), Target.sendMessageToTarget (a command inside a command), Target.exposeDevToolsProtocol
// (gives a page this protocol), Page.setDocumentContent (runs what it is given in whatever is there, and
// no tool of chrome-devtools-mcp uses it), Autofill.*, Extensions.*, PWA.*, and Security.*.
var methods = set(
	"Accessibility.disable", "Accessibility.enable", "Accessibility.getFullAXTree", "Accessibility.queryAXTree",
	"Animation.disable", "Animation.enable",
	"Audits.disable", "Audits.enable",
	"Browser.getVersion", "Browser.getWindowBounds", "Browser.getWindowForTarget", "Browser.setContentsSize", "Browser.setWindowBounds",
	"CSS.disable", "CSS.enable", "CSS.getAnimatedStylesForNode", "CSS.getBackgroundColors", "CSS.getComputedStyleForNode",
	"CSS.getEnvironmentVariables", "CSS.getInlineStylesForNode", "CSS.getMatchedStylesForNode", "CSS.getPlatformFontsForNode",
	"CSS.getStyleSheetText", "CSS.startRuleUsageTracking", "CSS.stopRuleUsageTracking", "CSS.takeComputedStyleUpdates",
	"CSS.trackComputedStyleUpdates", "CSS.trackComputedStyleUpdatesForNode",
	"Debugger.disable", "Debugger.enable", "Debugger.evaluateOnCallFrame", "Debugger.getPossibleBreakpoints", "Debugger.getScriptSource",
	"Debugger.pause", "Debugger.removeBreakpoint", "Debugger.resume", "Debugger.setAsyncCallStackDepth", "Debugger.setBlackboxPatterns",
	"Debugger.setBlackboxExecutionContexts", "Debugger.setBlackboxedRanges", "Debugger.setBreakpoint", "Debugger.setBreakpointByUrl", "Debugger.setBreakpointsActive",
	"Debugger.setPauseOnExceptions", "Debugger.setSkipAllPauses",
	"DOM.describeNode", "DOM.disable", "DOM.enable", "DOM.getDocument", "DOM.getFrameOwner", "DOM.pushNodeByPathToFrontend",
	"DOM.pushNodesByBackendIdsToFrontend", "DOM.requestChildNodes", "DOM.requestNode", "DOM.resolveNode", "DOM.scrollIntoViewIfNeeded",
	"DOM.setFileInputFiles",
	"DOMDebugger.getEventListeners",
	"Emulation.clearDeviceMetricsOverride", "Emulation.clearGeolocationOverride", "Emulation.clearIdleOverride",
	"Emulation.setAutomationOverride", "Emulation.setCPUThrottlingRate", "Emulation.setDefaultBackgroundColorOverride",
	"Emulation.setDeviceMetricsOverride", "Emulation.setEmulatedMedia", "Emulation.setEmulatedVisionDeficiency",
	"Emulation.setFocusEmulationEnabled", "Emulation.setGeolocationOverride", "Emulation.setIdleOverride", "Emulation.setLocaleOverride",
	"Emulation.setScriptExecutionDisabled", "Emulation.setTimezoneOverride", "Emulation.setTouchEmulationEnabled",
	"HeapProfiler.collectGarbage", "HeapProfiler.disable", "HeapProfiler.enable", "HeapProfiler.takeHeapSnapshot",
	"Input.dispatchDragEvent", "Input.dispatchKeyEvent", "Input.dispatchMouseEvent", "Input.dispatchTouchEvent", "Input.insertText",
	"Input.setInterceptDrags",
	"IO.close", "IO.read",
	"Log.disable", "Log.enable", "Log.startViolationsReport", "Log.stopViolationsReport",
	"Network.clearBrowserCache", "Network.disable", "Network.emulateNetworkConditions", "Network.emulateNetworkConditionsByRule",
	"Network.enable", "Network.getRequestPostData", "Network.getResponseBody", "Network.loadNetworkResource",
	"Network.overrideNetworkState", "Network.setAttachDebugStack", "Network.setBlockedURLs", "Network.setBypassServiceWorker", "Network.setCacheDisabled",
	"Network.setExtraHTTPHeaders", "Network.setUserAgentOverride", "Network.streamResourceContent",
	"Overlay.disable", "Overlay.enable",
	"Page.addScriptToEvaluateOnNewDocument", "Page.bringToFront", "Page.captureScreenshot", "Page.close", "Page.createIsolatedWorld",
	"Page.disable", "Page.enable", "Page.getFrameTree", "Page.getNavigationHistory", "Page.getResourceTree", "Page.handleJavaScriptDialog",
	"Page.navigate", "Page.navigateToHistoryEntry", "Page.printToPDF", "Page.reload", "Page.removeScriptToEvaluateOnNewDocument",
	"Page.screencastFrameAck", "Page.setBypassCSP", "Page.setInputVisualization",
	"Page.setInterceptFileChooserDialog", "Page.setLifecycleEventsEnabled", "Page.startScreencast", "Page.startScreenRecording",
	"Page.stopScreencast", "Page.stopScreenRecording",
	"Performance.disable", "Performance.enable", "Performance.getMetrics",
	"Profiler.disable", "Profiler.enable", "Profiler.startPreciseCoverage", "Profiler.stopPreciseCoverage", "Profiler.takePreciseCoverage",
	"Runtime.addBinding", "Runtime.callFunctionOn", "Runtime.disable", "Runtime.enable", "Runtime.evaluate", "Runtime.getExceptionDetails",
	"Runtime.getIsolateId", "Runtime.getProperties", "Runtime.queryObjects", "Runtime.releaseObject", "Runtime.releaseObjectGroup", "Runtime.removeBinding",
	"Runtime.runIfWaitingForDebugger", "Runtime.setAsyncCallStackDepth",
	"Storage.clearDataForOrigin", "Storage.getStorageKey", "Storage.getStorageKeyForFrame", "Storage.getUsageAndQuota",
	"Target.attachToTarget", "Target.closeTarget", "Target.createBrowserContext", "Target.createTarget", "Target.detachFromTarget",
	"Target.disposeBrowserContext", "Target.getBrowserContexts", "Target.getTargetInfo", "Target.getTargets", "Target.setAutoAttach",
	"Target.setDiscoverTargets",
	"Tracing.end", "Tracing.start",
)

// onRefusedPage are the only commands for a page that agents may not use, such as a settings page of
// the browser that the user has opened: those that neither read it nor run anything in it, so that a
// client can attach to it and leave it again.
var onRefusedPage = set(
	"Page.bringToFront", "Page.close", "Page.enable", "Page.getFrameTree", "Page.getNavigationHistory", "Page.navigate",
	"Page.navigateToHistoryEntry", "Page.setLifecycleEventsEnabled",
	"Network.enable", "Runtime.enable", "Runtime.runIfWaitingForDebugger",
	"Target.detachFromTarget", "Target.getTargetInfo", "Target.setAutoAttach",
)

// passesFromRefusedPage reports whether an event of a page that agents may not use is passed on: only
// those that say what the tab does, and nothing of what it shows.
func (g gate) passesFromRefusedPage(method string, params json.RawMessage) bool {
	var p struct {
		DocumentURL string `json:"documentURL"`
		Response    struct {
			URL string `json:"url"`
		} `json:"response"`
	}
	switch method {
	case "Page.javascriptDialogOpening", "Page.screencastFrame":
		return false
	case "Runtime.executionContextCreated", "Runtime.executionContextDestroyed", "Runtime.executionContextsCleared",
		"Network.loadingFinished", "Network.loadingFailed":
		return true
	// The requests of a website that the tab goes back to can come before the browser says where the
	// tab is.
	case "Network.requestWillBeSent":
		return json.Unmarshal(params, &p) == nil && p.DocumentURL != "" && g.pageAllowed(p.DocumentURL)
	case "Network.responseReceived":
		return json.Unmarshal(params, &p) == nil && p.Response.URL != "" && g.pageAllowed(p.Response.URL)
	}
	return strings.HasPrefix(method, "Target.") || strings.HasPrefix(method, "Inspector.") || strings.HasPrefix(method, "Page.")
}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, name := range names {
		m[name] = true
	}
	return m
}

var (
	errSite    = errors.New("The user does not let agents open this website.")
	errAddress = errors.New("FoxTerm only lets agents open websites: addresses that start with http:// or https://, and about:blank.")
	errPage    = errors.New("FoxTerm does not let agents use this page, because it is not a website that they may open.")
	errUpload  = errors.New("FoxTerm only lets agents upload files from the folder of their project.")
	errPaste   = errors.New("FoxTerm does not let agents paste the clipboard of the user.")
	errDrag    = errors.New("FoxTerm does not let agents drag files or the addresses of other things than websites into a page.")
	// errContext is what the browser says for a context that does not exist, which clients know.
	errContext = errors.New("Cannot find context with specified id")
)

// command is a message of an agent.
type command struct {
	id        json.Number
	method    string
	sessionID string // "" for the browser
	params    map[string]any
}

// crowded reports whether a message has more than most values. Many small values take far more memory
// than their bytes, so this is checked before the message is read into them.
func crowded(data []byte, most int) bool {
	count, quoted := 0, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case !quoted && (c == ',' || c == '[' || c == '{'):
			if count++; count > most {
				return true
			}
		}
	}
	return false
}

// parseCommand reads a message of an agent. Whatever the bridge checks comes from what it returns, and
// so does what the browser gets.
func parseCommand(data []byte) (command, error) {
	invalid := errors.New("not a command of the protocol")
	if crowded(data, maxElements) {
		return command{}, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var message map[string]any
	if err := decoder.Decode(&message); err != nil {
		return command{}, invalid
	}
	if _, err := decoder.Token(); err != io.EOF {
		return command{}, invalid
	}
	var c command
	var ok bool
	if c.id, ok = message["id"].(json.Number); !ok {
		return command{}, invalid
	}
	if id, err := c.id.Int64(); err != nil || id < 0 || id >= ownIDs {
		return command{}, invalid
	}
	if c.method, ok = message["method"].(string); !ok || c.method == "" {
		return command{}, invalid
	}
	if v, there := message["sessionId"]; there {
		if c.sessionID, ok = v.(string); !ok {
			return command{}, invalid
		}
	}
	if v, there := message["params"]; there {
		if c.params, ok = v.(map[string]any); !ok {
			return command{}, invalid
		}
	}
	return c, nil
}

// gate is what a command is checked against.
type gate struct {
	sites Sites
	// upload returns the real path of a file that the agent may put into a page.
	upload func(path string) (string, bool)
	// refusedPage reports that the command is for a page that agents may not use.
	refusedPage bool
	// page returns the address of a target. ok is false for one that is not known, or that is on its
	// way to something else than a website.
	page func(targetID string) (address string, ok bool)
	// history returns the address of an entry in the history of the page of the command.
	history func(entry string) (string, bool)
	// compiles reports whether JavaScript is a whole script, which the browser finds out without
	// running it.
	compiles func(source string) bool
}

// target reports whether agents may use a target.
func (g gate) target(id string) bool {
	address, ok := g.page(id)
	return ok && g.pageAllowed(address)
}

// check reports why an agent may not send the command. It also rewrites the parameters of those that
// are only let through in a narrower form.
func (g gate) check(c command) error {
	if !methods[c.method] {
		return errors.New("FoxTerm does not let agents use " + c.method + ".")
	}
	if g.refusedPage && !onRefusedPage[c.method] {
		return errPage
	}
	text := func(name string) string {
		s, _ := c.params[name].(string)
		return s
	}
	switch c.method {
	case "Page.navigate":
		// Not javascript:, which would run in whatever page is there when the browser gets to it.
		return g.address(text("url"))
	case "Target.createTarget":
		if text("url") == "" {
			return nil
		}
		return g.address(text("url"))
	case "Page.navigateToHistoryEntry":
		entry, _ := c.params["entryId"].(json.Number)
		address, ok := g.history(entry.String())
		if !ok {
			return errAddress
		}
		return g.address(address)
	case "Page.reload":
		// It would run in whatever is reloaded.
		if _, there := c.params["scriptToEvaluateOnLoad"]; there {
			return errors.New("FoxTerm does not let agents run a script with Page.reload.")
		}
	case "Network.loadNetworkResource":
		u, err := url.Parse(text("url"))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" {
			return errAddress
		}
		return g.address(text("url"))
	case "Target.attachToTarget":
		// Without flatten, commands travel inside other commands, which are not checked.
		if flat, _ := c.params["flatten"].(bool); !flat {
			return errors.New("FoxTerm only lets agents attach with flatten.")
		}
		if !g.target(text("targetId")) {
			return errPage
		}
	case "Target.setAutoAttach":
		auto, _ := c.params["autoAttach"].(bool)
		if flat, _ := c.params["flatten"].(bool); auto && !flat {
			return errors.New("FoxTerm only lets agents attach with flatten.")
		}
	case "Target.createBrowserContext":
		// A context with a proxy of its own would go around the refused sites.
		for name := range c.params {
			if name != "disposeOnDetach" {
				return errors.New("FoxTerm does not let agents set " + name + " of a browser context.")
			}
		}
	case "DOM.setFileInputFiles":
		return g.files(c.params["files"])
	case "Input.dispatchDragEvent":
		return g.drag(c.params["data"])
	case "Input.dispatchKeyEvent":
		// Editing commands by name, such as to paste.
		delete(c.params, "commands")
		if pastes(c.params) {
			return errPaste
		}
	case "Input.dispatchMouseEvent":
		// On Linux, the middle button pastes what the user has selected last, in any program.
		if text("button") == "middle" {
			return errPaste
		}
	case "Page.addScriptToEvaluateOnNewDocument":
		for name := range c.params {
			switch name {
			case "source", "worldName", "includeCommandLineAPI", "runImmediately":
			default:
				return errors.New("FoxTerm does not let agents set " + name + " of a script.")
			}
		}
		return g.websitesOnly(c.params, "source")
	case "Debugger.setBreakpoint", "Debugger.setBreakpointByUrl":
		return g.websitesOnly(c.params, "condition")
	case "Tracing.start":
		return tracing(c.params)
	}
	return nil
}

// onWebsite is JavaScript that is true in a document of a website, or in one that such a document has
// made. location cannot be changed by the script that follows, not even by what it declares.
const onWebsite = `(location.protocol === 'http:' || location.protocol === 'https:' || location.protocol === 'data:' || ` +
	`(location.protocol === 'about:' || location.protocol === 'blob:') && String(self.origin).slice(0, 4) === 'http')`

// websitesOnly lets the JavaScript of a script for new documents, or of the condition of a breakpoint,
// run in websites only. FoxTerm detaches the agent before a tab shows something else, but it can be too
// late: this does not depend on that. The script is put in a block of an if. So that it cannot end that
// block and go on after it, it has to be a whole script by itself. Its value is that of the block, as
// that of a condition has to be, and the functions that it declares are not there before the block
// runs.
func (g gate) websitesOnly(params map[string]any, name string) error {
	v, there := params[name]
	source, ok := v.(string)
	if name == "source" && !there || there && !ok {
		return errors.New("The " + name + " of a script or a breakpoint is a string.")
	}
	switch {
	case source == "" && name == "condition":
		params[name] = onWebsite
		return nil
	case source != "" && !g.compiles(source):
		return errors.New("FoxTerm does not let agents add JavaScript that it cannot check: it has a syntax error.")
	}
	params[name] = "if (" + onWebsite + ") {\n" + source + "\n}"
	return nil
}

// pastes reports whether a key event puts the clipboard of the user into the page: Ctrl+V and Meta+V,
// with Shift too, Shift+Insert, and the key Paste.
func pastes(params map[string]any) bool {
	key, _ := params["key"].(string)
	code, _ := params["code"].(string)
	number := func(name string) int64 {
		n, _ := params[name].(json.Number)
		f, _ := n.Float64()
		return int64(f)
	}
	modifiers, vk := number("modifiers"), number("windowsVirtualKeyCode")
	const ctrl, meta, shift = 2, 4, 8
	switch {
	case key == "Paste" || code == "Paste":
		return true
	case modifiers&(ctrl|meta) != 0 && (vk == 'V' || strings.EqualFold(key, "v") || code == "KeyV"):
		return true
	}
	return modifiers&shift != 0 && (vk == 45 || key == "Insert" || code == "Insert")
}

// drag checks what is dragged into a page. Files would open in the browser, and so would the address of
// a link.
func (g gate) drag(data any) error {
	all, ok := data.(map[string]any)
	if !ok {
		return errDrag
	}
	for name, value := range all {
		switch name {
		case "dragOperationsMask":
		case "files":
			if files, ok := value.([]any); !ok || len(files) > 0 {
				return errDrag
			}
		case "items":
			items, ok := value.([]any)
			if !ok {
				return errDrag
			}
			for _, item := range items {
				fields, ok := item.(map[string]any)
				if !ok {
					return errDrag
				}
				kind, _ := fields["mimeType"].(string)
				switch strings.ToLower(strings.TrimSpace(kind)) {
				case "downloadurl":
					return errDrag
				case "text/uri-list", "url":
					list, _ := fields["data"].(string)
					for line := range strings.Lines(list) {
						line = strings.TrimRight(line, "\r\n")
						if line == "" || strings.HasPrefix(line, "#") {
							continue
						}
						if s := scheme(line); s != "http" && s != "https" || g.address(line) != nil {
							return errDrag
						}
					}
				}
			}
		default:
			return errDrag
		}
	}
	return nil
}

// traceCategories are what chrome-devtools-mcp traces. Others record far more, such as the traffic of
// every site.
var traceCategories = set(
	"-*", "*", "blink.console", "blink.user_timing", "blink.webdx_feature_usage", "cppgc", "devtools.timeline", "latencyInfo", "loading",
	"navigation", "rail", "v8", "v8.execute",
	"disabled-by-default-devtools.target-rundown", "disabled-by-default-devtools.timeline",
	"disabled-by-default-devtools.timeline.frame", "disabled-by-default-devtools.timeline.stack",
	"disabled-by-default-devtools.v8-source-rundown", "disabled-by-default-devtools.v8-source-rundown-sources",
	"disabled-by-default-layout_shift.debug", "disabled-by-default-lighthouse", "disabled-by-default-v8.cpu_profiler",
	"disabled-by-default-v8.cpu_profiler.hires", "disabled-by-default-v8.inspector",
)

// traceScreenshots records pictures of whatever the browser shows, also of pages that the agent may not
// use, so it is left out of what is traced.
const traceScreenshots = "disabled-by-default-devtools.screenshot"

// tracing keeps Tracing.start to what chrome-devtools-mcp sends, without the pictures.
func tracing(params map[string]any) error {
	refused := errors.New("FoxTerm does not let agents trace this.")
	// categories checks a list, and returns it without the pictures.
	categories := func(list []string) ([]string, bool) {
		kept := []string{}
		for _, entry := range list {
			var names []string
			for _, name := range strings.Split(entry, ",") {
				if name != traceScreenshots {
					if !traceCategories[name] {
						return nil, false
					}
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				kept = append(kept, strings.Join(names, ","))
			}
		}
		return kept, true
	}
	for name, value := range params {
		switch name {
		case "transferMode":
			if value != "ReturnAsStream" {
				return refused
			}
		case "options":
			if value != "sampling-frequency=10000" {
				return refused
			}
		case "categories":
			text, ok := value.(string)
			if !ok {
				return refused
			}
			kept, ok := categories([]string{text})
			if !ok {
				return refused
			}
			params[name] = strings.Join(kept, ",")
		case "traceConfig":
			config, ok := value.(map[string]any)
			if !ok {
				return refused
			}
			for field, v := range config {
				switch field {
				case "traceBufferSizeInKb":
					if n, ok := v.(json.Number); !ok {
						return refused
					} else if size, err := n.Int64(); err != nil || size < 0 || size > 1_200_000 {
						return refused
					}
				case "includedCategories", "excludedCategories":
					values, ok := v.([]any)
					if !ok {
						return refused
					}
					texts := make([]string, 0, len(values))
					for _, value := range values {
						text, ok := value.(string)
						if !ok {
							return refused
						}
						texts = append(texts, text)
					}
					kept, ok := categories(texts)
					if !ok {
						return refused
					}
					config[field] = kept
				default:
					return refused
				}
			}
		default:
			return refused
		}
	}
	return nil
}

// files checks a list of files that are put into a page, and replaces each with its real path, so that
// the browser opens what has been checked.
func (g gate) files(list any) error {
	files, ok := list.([]any)
	if !ok && list != nil {
		return errUpload
	}
	for i, v := range files {
		path, _ := v.(string)
		real, ok := g.upload(path)
		if !ok {
			return errUpload
		}
		files[i] = real
	}
	return nil
}

// address checks an address that an agent asks the browser to go to.
func (g gate) address(address string) error {
	// A browser drops some of these characters, and would then read another address than the one that
	// is checked.
	if strings.ContainsFunc(address, func(r rune) bool { return r < ' ' || r == 0x7f }) || strings.TrimSpace(address) != address {
		return errAddress
	}
	switch scheme(address) {
	case "http", "https", "about", "data", "blob":
		if g.pageAllowed(address) {
			return nil
		}
		if scheme(address) == "about" {
			return errAddress
		}
		return errSite
	}
	return errAddress
}

// pageAllowed reports whether agents may use a page with this address: a website that is not refused,
// an empty page, or content that a page has made itself. Everything else is not, such as the files of
// the computer, and the settings and extensions of the browser.
func (g gate) pageAllowed(address string) bool {
	if address == "" {
		return true
	}
	switch scheme(address) {
	case "http", "https":
		if g.sites == nil {
			return true
		}
		u, err := url.Parse(withoutPath(address))
		// What cannot be read cannot be compared with the list.
		return err == nil && !g.sites.Refuses(u)
	case "data":
		return true
	case "blob":
		rest := address[len("blob:"):]
		return scheme(rest) == "" || (scheme(rest) == "http" || scheme(rest) == "https") && g.pageAllowed(rest) || rest == "null"
	case "about":
		// Other addresses of about: lead to pages of the browser, such as about:settings.
		rest := address[len("about:"):]
		if i := strings.IndexAny(rest, "?#"); i >= 0 {
			rest = rest[:i]
		}
		return rest == "blank" || rest == "srcdoc"
	case "chrome-error":
		// What the browser shows when a website cannot be loaded.
		return strings.HasPrefix(address, "chrome-error://chromewebdata")
	}
	return false
}

// withoutPath returns an address up to the end of its host and port, which is all that the list of
// refused sites looks at. A browser keeps characters in the rest that cannot be parsed here. A backslash
// ends the host for a browser too.
func withoutPath(address string) string {
	i := strings.Index(address, "://")
	if i < 0 {
		return address
	}
	if end := strings.IndexAny(address[i+3:], `/?#\`); end >= 0 {
		return address[:i+3+end]
	}
	return address
}

// scheme returns the scheme of an address in lower case, "" if it has none.
func scheme(address string) string {
	for i, r := range address {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
		case i > 0 && (r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'):
		case i > 0 && r == ':':
			return strings.ToLower(address[:i])
		default:
			return ""
		}
	}
	return ""
}
