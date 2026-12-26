package browser

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"foxterm/internal/infra/realpath"
)

// chrome-devtools-mcp reads and writes files itself, outside the bridge: a tool that saves its result
// takes a path, and writes anywhere in the folders that the AI CLI shares with it, which include the
// project. A web page that misleads an agent could have it write the settings of the CLI there, with
// hooks and permissions, and so run programs without the user ever being asked.
//
// So the server never runs on its own. The AI CLI starts FoxTerm, which starts the server and stands
// between the two. It lets the server write only into the temporary folder of the session, and passes
// on only the methods, tools, and parameters that it knows. What is new or different is refused.
//
// When the user stops the browser, the bridge cuts the server off, but a tool that only waits would go
// on until its own time is up, and others would fail with an error about the connection. So the guard
// also watches for that, ends the server, and answers in its place from then on.

// ProxyCommand is the argument of FoxTerm that runs the browser tools behind that guard:
// foxterm browser-tools <temporary folder> <program> [argument...]
const ProxyCommand = "browser-tools"

const (
	// maxRequest is the largest message that is read from the AI CLI. What the server says is passed on
	// as it comes, however large it is, such as a picture of a page.
	maxRequest = 8 << 20
	// stopTimeout is how long the server gets to close after its input has ended.
	stopTimeout = 10 * time.Second
	// How often the guard looks whether the user has stopped the browser, while nothing else happens.
	haltPoll = 100 * time.Millisecond
	// How long a message of the server that is on its way gets to finish then.
	haltWait = 500 * time.Millisecond
)

// What a mark in front of the name of a parameter means. A parameter without one is not a file.
const (
	writesFile   = '>' // a file that the server writes
	writesFolder = '/' // a folder that the server writes into
	uploadsFiles = '<' // files that are given to the page
)

// ToolNames returns the names of the tools that an agent is offered.
func ToolNames() []string {
	return slices.Sorted(maps.Keys(toolParams))
}

// toolParams has the tools of chrome-devtools-mcp 1.17.0 that FoxTerm's settings of it offer, with
// their parameters. A new version, or another setting, has to be checked against this list: what is not
// in it is refused. The parameter sourcePath of evaluate_script is left out on purpose: the server would
// read the file, or fetch the address, itself.
var toolParams = map[string]string{
	"click":                            "pageId uid dblClick includeSnapshot",
	"close_page":                       "pageId",
	"drag":                             "pageId from_uid to_uid includeSnapshot",
	"emulate":                          "pageId networkConditions cpuThrottlingRate geolocation userAgent colorScheme forcedColors prefersContrast prefersReducedMotion viewport extraHttpHeaders",
	"evaluate_script":                  "pageId function format args >filePath dialogAction waitForStableDom",
	"fill":                             "pageId uid value includeSnapshot",
	"fill_form":                        "pageId elements includeSnapshot",
	"get_console_message":              "pageId msgid",
	"get_css_styles":                   "pageId uid pageSize pageIdx computedProperties",
	"get_network_request":              "pageId reqid >requestFilePath >responseFilePath",
	"handle_dialog":                    "pageId action promptText",
	"hover":                            "pageId uid includeSnapshot",
	"lighthouse_audit":                 "pageId mode device /outputDirPath",
	"list_console_messages":            "pageId pageSize pageIdx types includePreservedMessages includeStackTraces",
	"list_network_requests":            "pageId pageSize pageIdx resourceTypes includePreservedRequests",
	"list_pages":                       "",
	"navigate_page":                    "pageId type url ignoreCache handleBeforeUnload initScript timeout",
	"new_page":                         "url background isolatedContext timeout",
	"performance_analyze_custom_track": "pageId trackName trackGroup min max pageSize pageIdx",
	"performance_analyze_insight":      "pageId insightSetId insightName",
	"performance_start_trace":          "pageId reload autoStop ignoreCache >filePath",
	"performance_stop_trace":           "pageId >filePath",
	"press_key":                        "pageId key includeSnapshot",
	"resize_page":                      "pageId width height",
	"screencast_start":                 "pageId >filePath browserWindow",
	"screencast_stop":                  "pageId",
	"select_page":                      "pageId bringToFront",
	"set_logpoints":                    "pageId logpoints",
	"take_heapsnapshot":                "pageId >filePath",
	"take_screenshot":                  "pageId format quality uid fullPage omitBackground >filePath",
	"take_snapshot":                    "pageId verbose >filePath",
	"type_text":                        "pageId text submitKey",
	"upload_file":                      "pageId uid <filePaths includeSnapshot",
	"wait_for":                         "pageId text timeout visible",
}

// The messages of the AI CLI that the server gets: requests that it answers, and notes without an
// answer.
var (
	proxyRequests      = []string{"initialize", "ping", "tools/list", "tools/call", "logging/setLevel"}
	proxyNotifications = []string{"notifications/initialized", "notifications/cancelled", "notifications/progress", "notifications/roots/list_changed"}
)

// serverEnv are the variables that the server always runs with: its temporary files go into temp, and it
// sends nothing about its use, does not ask for a newer version, and reads no configuration but the one
// it is given.
func serverEnv(temp string) map[string]string {
	return map[string]string{
		"TMPDIR": temp, "TEMP": temp, "TMP": temp,
		"CHROME_DEVTOOLS_MCP_NO_USAGE_STATISTICS": "1",
		"CHROME_DEVTOOLS_MCP_NO_UPDATE_CHECKS":    "1",
		"CHROME_DEVTOOLS_MCP_NO_CONFIG_DISCOVERY": "1",
	}
}

// RunProxy runs the server behind the guard until the AI CLI or the server ends. args are those that
// follow ProxyCommand.
func RunProxy(args []string, in io.Reader, out, log io.Writer) error {
	if len(args) < 2 || !filepath.IsAbs(args[0]) {
		return errors.New("usage: foxterm " + ProxyCommand + " <temporary folder> <program> [argument...]")
	}
	temp := filepath.Clean(args[0])
	real, err := realpath.Resolve(temp)
	if err != nil {
		return fmt.Errorf("the temporary folder of the browser tools is gone: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	client := &lines{w: out}
	p := &guard{
		temp: temp, real: real, cwd: cwd, client: client,
		marker: filepath.Join(filepath.Dir(temp), stoppedFile),
	}

	cmd := exec.Command(args[1], args[2:]...)
	cmd.Env = os.Environ()
	for name, value := range serverEnv(temp) {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	// Anything that it writes without a folder stays in the temporary one too.
	cmd.Dir = real
	cmd.Stderr = log
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	server, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	answers, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start the browser tools: %w", err)
	}
	p.kill = func() { _ = cmd.Process.Kill() }
	ended := make(chan struct{})
	defer close(ended)
	go p.watch(ended)
	// The server has ended, or the AI CLI no longer reads.
	relayed := make(chan error, 1)
	go func() { relayed <- p.relay(bufio.NewReaderSize(answers, 64<<10)) }()
	// The AI CLI has ended, or sent what cannot be passed on.
	served := make(chan error, 1)
	go func() { served <- p.serve(bufio.NewReaderSize(in, 64<<10), server, client) }()

	stop := func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	select {
	case err := <-served:
		_ = server.Close()
		if err != nil {
			stop()
			return err
		}
		select {
		case <-relayed:
		case <-time.After(stopTimeout):
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil
	case err := <-relayed:
		if err != nil {
			stop()
			return err
		}
		// The guard has ended it, or it ended because the browser was stopped: the AI CLI still gets
		// answers, until it ends.
		if p.lookForStop() {
			_ = cmd.Wait()
			return <-served
		}
		return cmd.Wait()
	}
}

// guard decides what of the AI CLI reaches the server.
type guard struct {
	// temp is the only folder that the server may write into, and real is the same without links.
	temp, real string
	// cwd is the folder that the AI CLI started the tools in, which relative paths of uploads start at.
	cwd string
	// marker is the file that the bridge writes when the user stops the browser.
	marker string
	client *lines
	kill   func()

	mu sync.Mutex
	// why is why the browser was stopped, "" while it was not.
	why string
	// pending are the requests of the AI CLI that the server has not answered yet, by their ID as JSON.
	pending map[string]pendingRequest
}

type pendingRequest struct {
	id     any
	method string
}

// serve passes on the messages of the AI CLI until it ends.
func (g *guard) serve(in *bufio.Reader, server io.Writer, client *lines) error {
	for {
		line, err := readLine(in, maxRequest)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		g.lookForStop()
		forward, reply := g.filter(line)
		if reply != nil {
			if err := client.write(reply); err != nil {
				return nil // the AI CLI is gone
			}
		}
		if forward != nil {
			if _, err := server.Write(forward); err != nil && !g.lookForStop() {
				return nil // the server has ended, which the other side notices
			}
		}
	}
}

// readLine reads one message of at most limit bytes. Half a message at the end is dropped.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return nil, errors.New("a message of the AI CLI is too large for the browser tools")
		}
		line = append(line, part...)
		switch {
		case err == nil:
			return line, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, err
		}
	}
}

// filter takes one message of the AI CLI and returns what the server gets, and what is answered in its
// place. Either can be nil. What the server gets is written anew from what has been checked, so that it
// cannot read the same message another way.
func (g *guard) filter(line []byte) (forward, reply []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(line))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, rpcError(nil, -32700, "Parse error")
	}
	// Maps, not structs: a struct would also take names that only differ in case.
	message, ok := value.(map[string]any)
	if !ok || message["jsonrpc"] != "2.0" {
		return nil, rpcError(nil, -32600, "FoxTerm passes on one JSON-RPC 2.0 message at a time")
	}
	id, hasID := message["id"]
	out := map[string]any{"jsonrpc": "2.0"}
	if hasID {
		out["id"] = id
	}
	raw, hasMethod := message["method"]
	if !hasMethod {
		// An answer to the server, such as the folders of the project.
		if !hasID || g.halted() {
			return nil, nil
		}
		for _, name := range []string{"result", "error"} {
			if v, ok := message[name]; ok {
				out[name] = v
			}
		}
		return encode(out), nil
	}
	method, ok := raw.(string)
	switch why := g.stopped(); {
	case !ok:
		return nil, rpcError(id, -32600, "Invalid request")
	case why != "" && !hasID:
		return nil, nil
	case why != "":
		return nil, stoppedAnswer(pendingRequest{id, method}, why)
	case !hasID:
		if !slices.Contains(proxyNotifications, method) {
			return nil, nil
		}
	case !slices.Contains(proxyRequests, method):
		return nil, rpcError(id, -32601, "Method not found")
	}
	out["method"] = method
	params, hasParams := message["params"]
	if method == "tools/call" {
		call, why := g.check(params)
		if why != nil {
			return nil, toolError(id, why.Error())
		}
		out["params"] = call
	} else if hasParams {
		out["params"] = params
	}
	if method == "notifications/cancelled" {
		g.cancelled(params)
	} else if hasID {
		// The browser can be stopped at any moment: who registers after that answers itself.
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.why != "" {
			return nil, stoppedAnswer(pendingRequest{id, method}, g.why)
		}
		if g.pending == nil {
			g.pending = map[string]pendingRequest{}
		}
		g.pending[requestKey(id)] = pendingRequest{id, method}
	}
	return encode(out), nil
}

// stopped is why the browser was stopped, "" while it was not.
func (g *guard) stopped() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.why
}

func (g *guard) halted() bool { return g.stopped() != "" }

// watch looks for the marker until ended closes, also while neither side says anything.
func (g *guard) watch(ended <-chan struct{}) {
	tick := time.NewTicker(haltPoll)
	defer tick.Stop()
	for !g.lookForStop() {
		select {
		case <-tick.C:
		case <-ended:
			return
		}
	}
}

// lookForStop reports whether the browser has been stopped, and halts the guard when it first sees that.
func (g *guard) lookForStop() bool {
	if g.halted() {
		return true
	}
	why, err := os.ReadFile(g.marker)
	if err != nil {
		return false
	}
	g.halt(cmp.Or(string(why), whyStopped))
	return true
}

// halt answers every request that the server still has with why the browser was stopped, and ends the
// server. The caller holds no lock.
func (g *guard) halt(why string) {
	g.mu.Lock()
	first := g.why == ""
	if first {
		g.why = why
	}
	g.mu.Unlock()
	if !first {
		return
	}
	// A message of the server that is on its way is finished first, unless that takes too long.
	late := time.AfterFunc(haltWait, g.kill)
	g.client.mu.Lock()
	late.Stop()
	g.mu.Lock()
	pending := g.pending
	g.pending = nil
	g.mu.Unlock()
	for _, key := range slices.Sorted(maps.Keys(pending)) {
		_, _ = g.client.w.Write(stoppedAnswer(pending[key], why))
	}
	g.client.mu.Unlock()
	g.kill()
}

// stoppedAnswer answers a request after the browser was stopped. A tool gets a result that is an error,
// which the agent reads.
func stoppedAnswer(r pendingRequest, why string) []byte {
	switch r.method {
	case "tools/call":
		return toolError(r.id, why)
	case "ping":
		return encode(map[string]any{"jsonrpc": "2.0", "id": r.id, "result": map[string]any{}})
	}
	return rpcError(r.id, -32000, why)
}

func toolError(id any, why string) []byte {
	return encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
		"content": []any{map[string]any{"type": "text", "text": why}}, "isError": true,
	}})
}

// requestKey is the ID of a request as one string, however it was written.
func requestKey(id any) string {
	key, _ := json.Marshal(id)
	return string(key)
}

// cancelled forgets a request that the AI CLI no longer waits for.
func (g *guard) cancelled(params any) {
	p, _ := params.(map[string]any)
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.pending, requestKey(p["requestId"]))
}

// answered forgets the request that a whole message of the server answers, if it is an answer.
func (g *guard) answered(m messageScan) {
	if m.hasMethod || m.id == nil {
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(m.id))
	decoder.UseNumber()
	var id any
	if decoder.Decode(&id) != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.pending, requestKey(id))
}

// messageScan reads the ID of a message of the server, and whether it has a method, while the message
// passes by in pieces, so that it is never kept whole.
type messageScan struct {
	depth             int
	inString, escaped bool
	// token is the name or short value at the top of the message that is being read, and name the last
	// name there.
	token     []byte
	name      string
	id        []byte
	hasMethod bool
}

// maxToken is the most that is kept of a name or an ID.
const maxToken = 256

func (s *messageScan) write(p []byte) {
	for i := 0; i < len(p); i++ {
		c := p[i]
		top := s.depth == 1
		if s.inString {
			// Below the top, such as in a large picture, only the end of the string counts.
			if !top && !s.escaped && c != '"' && c != '\\' {
				rest := p[i:]
				n := bytes.IndexByte(rest, '"')
				if n < 0 {
					n = len(rest)
				}
				if m := bytes.IndexByte(rest[:n], '\\'); m >= 0 {
					n = m
				}
				i += n - 1
				continue
			}
			if top {
				s.keep(c)
			}
			switch {
			case s.escaped:
				s.escaped = false
			case c == '\\':
				s.escaped = true
			case c == '"':
				s.inString = false
			}
			continue
		}
		switch c {
		case '"':
			s.inString = true
			if top {
				s.keep(c)
			}
		case '{', '[':
			s.depth++
		case '}', ']':
			if top {
				s.member()
			}
			s.depth--
		case ':':
			if top {
				s.name, s.token = string(s.token), s.token[:0]
			}
		case ',':
			if top {
				s.member()
			}
		case ' ', '\t', '\r', '\n':
		default:
			if top {
				s.keep(c)
			}
		}
	}
}

func (s *messageScan) keep(c byte) {
	if len(s.token) < maxToken {
		s.token = append(s.token, c)
	}
}

// member ends one member at the top of the message.
func (s *messageScan) member() {
	switch s.name {
	case `"id"`:
		s.id = slices.Clone(s.token)
	case `"method"`:
		s.hasMethod = true
	}
	s.name, s.token = "", s.token[:0]
}

// check returns the parameters of a call of a tool as the server gets them, or why it does not get them.
func (g *guard) check(params any) (map[string]any, error) {
	call, ok := params.(map[string]any)
	if !ok {
		return nil, errors.New("FoxTerm cannot read this call of a browser tool.")
	}
	name, _ := call["name"].(string)
	list, known := toolParams[name]
	if !known {
		return nil, fmt.Errorf("FoxTerm does not offer the browser tool %q.", name)
	}
	out := map[string]any{"name": name}
	if meta, ok := call["_meta"]; ok {
		out["_meta"] = meta
	}
	raw, ok := call["arguments"]
	if !ok || raw == nil {
		return out, nil
	}
	arguments, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("FoxTerm cannot read the arguments of this call of a browser tool.")
	}
	kinds := map[string]byte{}
	for _, param := range strings.Fields(list) {
		switch param[0] {
		case writesFile, writesFolder, uploadsFiles:
			kinds[param[1:]] = param[0]
		default:
			kinds[param] = 0
		}
	}
	checked := map[string]any{}
	for key, value := range arguments {
		kind, known := kinds[key]
		if !known {
			return nil, fmt.Errorf("FoxTerm does not let the browser tool %s take the parameter %q. Leave it out.", name, key)
		}
		switch kind {
		case writesFile, writesFolder:
			path, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("The parameter %q has to be a path.", key)
			}
			// The server reads an empty one as none.
			if strings.TrimSpace(path) == "" {
				continue
			}
			path, err := g.output(path, kind == writesFolder)
			if err != nil {
				return nil, err
			}
			value = path
		case uploadsFiles:
			paths, ok := value.([]any)
			if !ok {
				return nil, fmt.Errorf("The parameter %q has to be a list of paths.", key)
			}
			absolute := make([]any, len(paths))
			for i, item := range paths {
				path, ok := item.(string)
				if !ok || strings.ContainsRune(path, 0) || isURL.MatchString(path) {
					return nil, fmt.Errorf("The parameter %q has to be a list of paths of files.", key)
				}
				if !filepath.IsAbs(path) {
					path = filepath.Join(g.cwd, path)
				}
				// Which files these may be is for the bridge to decide, which the browser cannot get around.
				absolute[i] = filepath.Clean(path)
			}
			value = absolute
		}
		checked[key] = value
	}
	out["arguments"] = checked
	return out, nil
}

// isURL matches an address with a scheme, which is at least two letters, unlike a drive of Windows.
var isURL = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z0-9+.-]+:`)

// output returns where the server may write for path: a place in the temporary folder that no link
// leads out of. folder means that the temporary folder itself will do.
func (g *guard) output(path string, folder bool) (string, error) {
	refused := fmt.Errorf("FoxTerm lets the browser tools write files only into the temporary folder of this session. Give a full path in %s, or leave the parameter out. To keep a result in the project, write it there with your own file tools.", g.temp)
	if strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return "", refused
	}
	// From here on, "." and ".." are gone, and the server gets this path, not the one given.
	path = filepath.Clean(path)
	var rest string
	found := false
	for _, root := range []string{g.temp, g.real} {
		if r, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(r) {
			rest, found = r, true
			break
		}
	}
	if !found || rest == "." && !folder {
		return "", refused
	}
	if rest == "." {
		return g.real, nil
	}
	at, missing := g.real, false
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		// Windows drops dots and spaces at the end of a name, and reads a colon as a stream of a file.
		if runtime.GOOS == "windows" && (strings.TrimRight(part, ". ") != part || strings.Contains(part, ":")) {
			return "", refused
		}
		at = filepath.Join(at, part)
		if missing {
			continue
		}
		switch st, err := os.Lstat(at); {
		case errors.Is(err, fs.ErrNotExist):
			missing = true
		case err != nil || st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
			return "", refused
		}
	}
	return at, nil
}

// encode writes a message on one line.
func encode(message map[string]any) []byte {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	// It was read from JSON, so it can be written as JSON.
	_ = encoder.Encode(message)
	return b.Bytes()
}

func rpcError(id any, code int, message string) []byte {
	return encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

// lines is the input of the AI CLI, which gets the messages of the server and answers of the guard, each
// line whole.
type lines struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lines) write(line []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err := l.w.Write(line)
	return err
}

// relay passes on what the server says, a piece at a time, so that no message is ever kept whole. Once
// the browser is stopped, it drops the messages: the guard has answered for the server. It returns nil
// when the server has ended.
func (g *guard) relay(from *bufio.Reader) error {
	l := g.client
	held, dropping := false, false
	var message messageScan
	defer func() {
		if held {
			l.mu.Unlock()
		}
	}()
	for {
		part, err := from.ReadSlice('\n')
		if len(part) > 0 {
			end := part[len(part)-1] == '\n'
			if !held && !dropping {
				// Before an answer that the stop itself has caused is passed on.
				g.lookForStop()
				l.mu.Lock()
				if dropping = g.halted(); dropping {
					l.mu.Unlock()
				} else {
					held = true
				}
			}
			if held {
				if _, err := l.w.Write(part); err != nil {
					return err
				}
				message.write(part)
				if end {
					g.answered(message)
					message = messageScan{}
					l.mu.Unlock()
					held = false
				}
			}
			if end {
				dropping = false
			}
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			// A message that was cut off ends here, so that what the guard writes next is one of its own.
			if held && g.halted() {
				_, _ = l.w.Write([]byte("\n"))
			}
			return nil
		}
	}
}
