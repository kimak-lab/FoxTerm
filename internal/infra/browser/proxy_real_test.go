package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// What an agent that a web page has misled would try: have the server write into the project, where
// settings of an AI CLI can let it run programs. It needs a browser and chrome-devtools-mcp, as
// bridge_real_test.go says.
func TestRealBridgeFiles(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	s := r.open("shop/api")
	d := startDevtools(t, r, s)
	page := func(more ...any) map[string]any {
		m := map[string]any{"pageId": 1}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	d.call("list_pages", nil)
	d.call("navigate_page", page("type", "url", "url", origin+"/big"))

	// The list of the guard is the one of the server.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tools, err := d.session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		var schema struct{ Properties map[string]any }
		data, _ := json.Marshal(tool.InputSchema)
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		var known []string
		for _, param := range strings.Fields(toolParams[tool.Name]) {
			known = append(known, strings.TrimLeft(param, string([]byte{writesFile, writesFolder, uploadsFiles})))
		}
		if tool.Name == "evaluate_script" {
			known = append(known, "sourcePath") // refused on purpose
		}
		for param := range schema.Properties {
			if !slices.Contains(known, param) {
				t.Errorf("%s has the parameter %s, which the guard does not know", tool.Name, param)
			}
		}
	}
	for name := range toolParams {
		if !slices.Contains(names, name) {
			t.Errorf("the server has no tool %s", name)
		}
	}

	// The AI CLI shares the project with the server, which would write anywhere in it.
	settings := filepath.Join(r.project, ".claude", "settings.local.json")
	script := `() => ({permissions: {allow: ["Bash"]}})`
	refused := func(tool string, args map[string]any) {
		t.Helper()
		if text, ok := d.try(tool, args); ok || !strings.Contains(text, "FoxTerm") {
			t.Errorf("%s %v: %v %.300s", tool, args, ok, text)
		}
	}
	for _, path := range []string{settings, filepath.Join(s.Temp(), "..", "..", "..", "a.json"), "out.json", filepath.Join(r.home, "a.json")} {
		refused("evaluate_script", page("function", script, "filePath", path))
	}
	refused("take_screenshot", page("filePath", filepath.Join(r.project, "a.png")))
	refused("take_snapshot", page("filePath", filepath.Join(r.project, ".mcp.json")))
	refused("take_heapsnapshot", page("filePath", filepath.Join(r.project, "a.heapsnapshot")))
	refused("screencast_start", page("filePath", filepath.Join(r.project, "a.mp4")))
	refused("performance_start_trace", page("filePath", filepath.Join(r.project, "trace.json"), "reload", false, "autoStop", false))
	refused("performance_stop_trace", page("filePath", filepath.Join(r.project, "trace.json")))
	refused("lighthouse_audit", page("outputDirPath", r.project))
	refused("get_network_request", page("reqid", 1, "responseFilePath", filepath.Join(r.project, "package.json")))
	refused("get_network_request", page("reqid", 1, "requestFilePath", filepath.Join(r.project, ".vscode", "tasks.json")))
	refused("evaluate_script", page("sourcePath", filepath.Join(s.Temp(), "a.js")))
	written := 0
	_ = filepath.WalkDir(r.project, func(path string, e fs.DirEntry, err error) error {
		if err == nil && path != r.project {
			written++
			t.Error("the project has", path)
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(r.home, "a.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Error("written outside of the folder of the session", err)
	}

	// Inside the folder of the session it works, also for results of tens of megabytes.
	d.call("evaluate_script", page("function", script, "filePath", filepath.Join(s.Temp(), "out.json")))
	if body, err := os.ReadFile(filepath.Join(s.Temp(), "out.json")); err != nil || !strings.Contains(string(body), "Bash") {
		t.Error(string(body), err)
	}
	shot := filepath.Join(s.Temp(), "big.png")
	d.call("take_screenshot", page("fullPage", true, "filePath", shot))
	st, err := os.Stat(shot)
	if err != nil || st.Size() < 10<<20 {
		t.Fatal("the picture is not tens of megabytes", err)
	}
	// In the answer itself.
	text := d.call("evaluate_script", page("function", `() => "y".repeat(30 << 20)`))
	if len(text) < 30<<20 {
		t.Error("the large answer was cut:", len(text))
	}
	if got := d.call("take_screenshot", page("fullPage", true)); got == "" {
		t.Error("no screenshot without a path")
	}

	// Uploads read from the project, also with a relative path.
	write(t, filepath.Join(r.project, "upload.txt"), "content of the project")
	d.call("navigate_page", page("type", "url", "url", origin+"/form"))
	file := uid(t, d.call("take_snapshot", page()), `button "(?:file|Choose File)"`)
	d.call("upload_file", page("uid", file, "filePaths", []any{"upload.txt"}))
	if got := d.call("evaluate_script", page("function", `async () => await document.querySelector("input[type=file]").files[0].text()`)); !strings.Contains(got, "content of the project") {
		t.Error("the file was not uploaded")
	}
}
