package browser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const fakeServerEnv = "FOXTERM_TEST_FAKE_BROWSER_TOOLS"

// fakeServer is an MCP server that does what the real one does with paths: it writes where a call says.
// Each answer has the line that it has got, its folder, and its TMPDIR.
func fakeServer() {
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage
			Params struct {
				Arguments map[string]any
			}
		}
		if json.Unmarshal(line, &message) != nil || message.ID == nil {
			continue
		}
		args := message.Params.Arguments
		for _, key := range []string{"filePath", "requestFilePath", "responseFilePath", "outputDirPath", "sourcePath"} {
			path, ok := args[key].(string)
			if !ok {
				continue
			}
			if key == "outputDirPath" {
				path = filepath.Join(path, "report.json")
			}
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			_ = os.WriteFile(path, []byte("written"), 0o600)
		}
		switch args["uid"] {
		case "hang":
			continue
		case "ask":
			// A request of the server with the ID of the call, which still has no answer.
			_, _ = os.Stdout.WriteString(`{"jsonrpc":"2.0","id":` + string(message.ID) + `,"method":"roots/list"}` + "\n")
			continue
		case "half":
			_, _ = os.Stdout.WriteString(`{"jsonrpc":"2.0","id":` + string(message.ID) + `,"result":{"half":"` + strings.Repeat("x", 100<<10))
			continue
		}
		cwd, _ := os.Getwd()
		big := ""
		if args["uid"] == "big" {
			big = strings.Repeat("x", 40<<20)
		}
		answer, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": map[string]any{
			"got": string(line), "cwd": cwd, "tmp": os.Getenv("TMPDIR"), "big": big,
		}})
		_, _ = os.Stdout.Write(append(answer, '\n'))
	}
}

// guarded runs RunProxy with fakeServer behind it, and returns a function that sends one line and
// returns the answer.
func guarded(t *testing.T, temp string) func(line string) map[string]any {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeServerEnv, "1")
	in, send := io.Pipe()
	receive, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- RunProxy([]string{temp, program}, in, out, os.Stderr)
		_ = out.Close()
	}()
	t.Cleanup(func() {
		_ = send.Close()
		go func() { _, _ = io.Copy(io.Discard, receive) }()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the guard did not end")
		}
	})
	answers := bufio.NewReader(receive)
	return func(line string) map[string]any {
		t.Helper()
		go func() { _, _ = io.WriteString(send, line+"\n") }()
		data, err := answers.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var answer map[string]any
		if err := json.Unmarshal(data, &answer); err != nil {
			t.Fatalf("%.200s: %v", data, err)
		}
		return answer
	}
}

func quote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func callLine(tool, arguments string) string {
	return `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}`
}

// refusedCall reports whether the guard has answered in the place of the server.
func refusedCall(answer map[string]any) bool {
	result, _ := answer["result"].(map[string]any)
	return result != nil && result["isError"] == true && result["got"] == nil
}

// The server writes files itself. Behind the guard it cannot write outside the folder of the session,
// whatever the agent calls it with: here, the settings of Claude Code in the project.
func TestProxyKeepsWritesInTemp(t *testing.T) {
	temp, project := t.TempDir(), t.TempDir()
	t.Chdir(project)
	ask := guarded(t, temp)
	target := filepath.Join(project, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Join(temp, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := []string{
		target,
		temp + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(project) + string(filepath.Separator) + "a.json",
		filepath.Join(temp, "sub") + "/../../escaped.json",
		temp + "-sibling/a.json",
		filepath.Dir(temp),
		temp, // the extension that the server adds would make a file beside it
		".claude/settings.local.json",
		"a.json",
		"../a.json",
		"file://" + target,
		"file://" + filepath.Join(temp, "a.json"),
		target + "\x00" + temp,
		" " + filepath.Join(temp, "a.json"),
	}
	if runtime.GOOS != "windows" {
		for name, to := range map[string]string{"out": project, "file": filepath.Join(project, "linked.json"), "gone": filepath.Join(project, "no", "where")} {
			if err := os.Symlink(to, filepath.Join(temp, name)); err != nil {
				t.Fatal(err)
			}
		}
		outside = append(outside, filepath.Join(temp, "out", "a.json"), filepath.Join(temp, "file"), filepath.Join(temp, "gone"),
			filepath.Join(temp, "out", "..", "out", "a.json"))
	}
	writes := []struct{ tool, param, more string }{
		{"evaluate_script", "filePath", `,"function":"() => 1"`},
		{"take_screenshot", "filePath", ""},
		{"take_snapshot", "filePath", ""},
		{"take_heapsnapshot", "filePath", ""},
		{"screencast_start", "filePath", ""},
		{"performance_start_trace", "filePath", ""},
		{"performance_stop_trace", "filePath", ""},
		{"get_network_request", "requestFilePath", ""},
		{"get_network_request", "responseFilePath", ""},
		{"lighthouse_audit", "outputDirPath", ""},
	}
	for _, w := range writes {
		for _, path := range outside {
			if w.param == "outputDirPath" && path == temp {
				continue
			}
			if got := ask(callLine(w.tool, `{"`+w.param+`":`+quote(path)+w.more+`}`)); !refusedCall(got) {
				t.Errorf("%s %s=%q reached the server: %v", w.tool, w.param, path, got)
			}
		}
	}
	// The same, written another way.
	for name, arguments := range map[string]string{
		"an escaped name":          `{"file\u0050ath":` + quote(target) + `}`,
		"a name twice":             `{"filePath":` + quote(filepath.Join(temp, "a.json")) + `,"filePath":` + quote(target) + `}`,
		"another case":             `{"FilePath":` + quote(target) + `}`,
		"a name that is not known": `{"file_path":` + quote(target) + `}`,
		"a script from a file":     `{"sourcePath":` + quote(filepath.Join(temp, "a.js")) + `}`,
		"a script from a site":     `{"sourcePath":"http://banned.test/a.js"}`,
		"not a path":               `{"filePath":["` + "x" + `"]}`,
	} {
		if got := ask(callLine("evaluate_script", arguments)); !refusedCall(got) {
			t.Errorf("%s reached the server: %v", name, got)
		}
	}
	if got := ask(callLine("save_everything", `{}`)); !refusedCall(got) {
		t.Error("an unknown tool reached the server", got)
	}
	for _, path := range []string{target, filepath.Join(project, "a.json"), filepath.Join(project, "linked.json"), filepath.Join(filepath.Dir(temp), "escaped.json")} {
		if _, err := os.Lstat(path); err == nil {
			t.Error("written:", path)
		}
	}
	if entries, _ := os.ReadDir(project); len(entries) != 0 {
		t.Error("the project has", entries)
	}

	// Inside the folder of the session, everything works, and the server gets the checked path.
	real, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatal(err)
	}
	for given, want := range map[string]string{
		filepath.Join(temp, "a.json"):                  filepath.Join(real, "a.json"),
		filepath.Join(real, "new", "deeper", "b.json"): filepath.Join(real, "new", "deeper", "b.json"),
		filepath.Join(temp, "sub") + "/../c.json":      filepath.Join(real, "c.json"),
	} {
		got := ask(callLine("take_screenshot", `{"filePath":`+quote(given)+`}`))
		result, _ := got["result"].(map[string]any)
		line, _ := result["got"].(string)
		if !strings.Contains(line, quote(want)) {
			t.Errorf("%s: %v", given, got)
			continue
		}
		if body, err := os.ReadFile(want); err != nil || string(body) != "written" {
			t.Error(given, err)
		}
		// Its own temporary files and relative ones stay there too.
		if result["cwd"] != real || result["tmp"] != temp {
			t.Errorf("cwd %v, TMPDIR %v", result["cwd"], result["tmp"])
		}
	}
	if got := ask(callLine("lighthouse_audit", `{"outputDirPath":`+quote(temp)+`}`)); refusedCall(got) {
		t.Error("the folder itself:", got)
	}
	// The answer of the server comes whole, however large it is.
	got := ask(callLine("click", `{"uid":"big"}`))
	if result, _ := got["result"].(map[string]any); result == nil || len(result["big"].(string)) != 40<<20 {
		t.Error("a large answer did not come through")
	}
}

func TestProxyMessages(t *testing.T) {
	temp, cwd := t.TempDir(), t.TempDir()
	real, err := filepath.EvalSymlinks(temp)
	if err != nil {
		t.Fatal(err)
	}
	g := &guard{temp: temp, real: real, cwd: cwd}
	// Passed on, written anew.
	for line, want := range map[string]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"roots":{}}}}`: `{"id":1,"jsonrpc":"2.0","method":"initialize","params":{"capabilities":{"roots":{}}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`:                                `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","result":{"roots":[]}}`:                                      `{"id":"a","jsonrpc":"2.0","result":{"roots":[]}}`,
		`{"jsonrpc":"2.0","id":12345678901234567890,"method":"ping"}`:                           `{"id":12345678901234567890,"jsonrpc":"2.0","method":"ping"}`,
		// The last of two counts, and only it is passed on.
		`{"jsonrpc":"2.0","id":2,"method":"resources/read","method":"tools/list"}`: `{"id":2,"jsonrpc":"2.0","method":"tools/list"}`,
		// What is not known is left out.
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","Method":"x","extra":1,"params":{"name":"list_pages","Arguments":{"filePath":"/x"},"task":{},"_meta":{"progressToken":1}}}`: `{"id":3,"jsonrpc":"2.0","method":"tools/call","params":{"_meta":{"progressToken":1},"name":"list_pages"}}`,
		callLine("take_screenshot", `{"filePath":"  ","fullPage":true}`): `{"id":7,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"fullPage":true},"name":"take_screenshot"}}`,
		// Uploads read, and the bridge decides which files a page gets.
		callLine("upload_file", `{"uid":"1_1","filePaths":["notes.txt",`+quote(filepath.Join(cwd, "a", "..", "b.txt"))+`]}`): `{"id":7,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"filePaths":[` +
			quote(filepath.Join(cwd, "notes.txt")) + `,` + quote(filepath.Join(cwd, "b.txt")) + `],"uid":"1_1"},"name":"upload_file"}}`,
	} {
		forward, reply := g.filter([]byte(line + "\r\n"))
		if strings.TrimSuffix(string(forward), "\n") != want || reply != nil {
			t.Errorf("%s\ngot  %s%s\nwant %s", line, forward, reply, want)
		}
	}
	// Answered or dropped, and never passed on.
	for line, code := range map[string]string{
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`:                                             "-32600",
		`{"jsonrpc":"2.0","id":1,"method":"ping"}{"jsonrpc":"2.0","id":2,"method":"tools/call"}`: "-32700",
		`not JSON`:                            "-32700",
		`{"id":1,"method":"ping"}`:            "-32600",
		`{"jsonrpc":"2.0","id":1,"method":7}`: "-32600",
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{}}`:                                            "-32601",
		`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"take_screenshot","arguments":{"filePath":"/x"}}}`: "",
		`{"jsonrpc":"2.0","method":"notifications/unknown"}`:                                                        "",
		`   `: "",
		callLine("upload_file", `{"filePaths":["http://banned.test/x"]}`):   "isError",
		callLine("upload_file", `{"filePaths":"/etc/passwd"}`):              "isError",
		callLine("take_screenshot", `["/x"]`):                               "isError",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":["click"]}`: "isError",
	} {
		forward, reply := g.filter([]byte(line))
		if forward != nil || code == "" && reply != nil || code != "" && !bytes.Contains(reply, []byte(code)) {
			t.Errorf("%s\n%s%s", line, forward, reply)
		}
	}
}

// A parameter that names a file or a folder must be marked as one, or the server would get any path.
func TestProxyMarksEveryPath(t *testing.T) {
	for tool, list := range toolParams {
		for _, param := range strings.Fields(list) {
			lower := strings.ToLower(param)
			marked := strings.ContainsAny(param[:1], string([]byte{writesFile, writesFolder, uploadsFiles}))
			if !marked && slices.ContainsFunc([]string{"path", "file", "dir", "folder"}, func(part string) bool { return strings.Contains(lower, part) }) {
				t.Errorf("%s: %s is not marked", tool, param)
			}
		}
	}
}

func TestProxyLimitsRequests(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader(strings.Repeat("x", maxRequest)+"\n"), 64)
	if _, err := readLine(r, maxRequest); err == nil {
		t.Error("a message larger than the limit was read")
	}
}
