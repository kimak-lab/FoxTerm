package host

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
	localfiles "foxterm/internal/infra/files"
)

// filesHost is a host with one project, an approved device, and nothing in the project yet.
func filesHost(t *testing.T) (a *app, d *device, p session.Project, info access.Device) {
	t.Helper()
	a = newApp(t)
	p = a.project()
	d, info = a.approved("Laptop")
	return a, d, p, info
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skip("cannot make links here:", err)
	}
}

// raw returns the answer to a request as it arrived.
func (d *device) body(op string, args any) (json.RawMessage, *api.Error) {
	d.t.Helper()
	answer, err := d.send(d.began, op, args)
	if err != nil {
		d.t.Fatal(err)
	}
	var result json.RawMessage
	e := d.await(op, answer, &result)
	return result, e
}

// pieces asks for all pieces after the first one, and checks their sizes.
func (d *device) pieces(first api.FilePart) []byte {
	d.t.Helper()
	data := first.Data
	for part := first; ; {
		if len(part.Data) > filePiece {
			d.t.Fatal("a piece has", len(part.Data), "bytes")
		}
		if part.Next == 0 {
			return data
		}
		var next api.FilePart
		d.must(api.FilesMore, api.MoreArgs{Next: part.Next}, &next)
		data, part = append(data, next.Data...), next
	}
}

func (d *device) listFiles(project, path string) files.Listing {
	d.t.Helper()
	var first api.FilePart
	d.must(api.FilesList, api.FilesArgs{ProjectID: project, Path: path}, &first)
	var list files.Listing
	if err := json.Unmarshal(d.pieces(first), &list); err != nil {
		d.t.Fatal(err)
	}
	return list
}

func (d *device) readFile(project, path string, reveal bool) (files.File, string) {
	d.t.Helper()
	var start api.FileStart
	d.must(api.FilesRead, api.ReadFileArgs{ProjectID: project, Path: path, Reveal: reveal}, &start)
	if start.Text != "" {
		d.t.Error("the text is not in the pieces")
	}
	return start.File, string(d.pieces(start.FilePart))
}

func TestFilesOfAProject(t *testing.T) {
	_, d, p, _ := filesHost(t)
	write(t, filepath.Join(p.Path, "src", "cart.ts"), "export const total = 0;\n")
	write(t, filepath.Join(p.Path, "a.txt"), "hello")
	write(t, filepath.Join(p.Path, "image"), "a\x00b")

	list := d.listFiles(p.ID, "")
	want := []files.Entry{{Name: "src", Dir: true}, {Name: "a.txt"}, {Name: "image"}}
	if !slices.Equal(list.Entries, want) || list.Truncated {
		t.Errorf("%+v", list)
	}
	if list := d.listFiles(p.ID, "src"); !slices.Equal(list.Entries, []files.Entry{{Name: "cart.ts"}}) {
		t.Errorf("%+v", list)
	}
	// Paths have "/" on every system.
	file, text := d.readFile(p.ID, "src/cart.ts", false)
	if text != "export const total = 0;\n" || file.Size != int64(len(text)) || file.Secret || file.Binary || file.Truncated {
		t.Errorf("%+v %q", file, text)
	}
	if file, text := d.readFile(p.ID, "image", false); !file.Binary || text != "" {
		t.Errorf("%+v %q", file, text)
	}
	var there []bool
	d.must(api.FilesExist, api.FilesExistArgs{ProjectID: p.ID, Paths: []string{"a.txt", "src", "gone", "../a.txt", "src/cart.ts"}}, &there)
	if !slices.Equal(there, []bool{true, false, false, false, true}) {
		t.Error(there)
	}
	d.must(api.FilesExist, api.FilesExistArgs{ProjectID: p.ID, Paths: slices.Repeat([]string{"a.txt"}, 100)}, &there)
	if len(there) != api.MaxFilesExist {
		t.Error(len(there))
	}
}

// What JSON would make much larger than a frame can be arrives whole, in small pieces.
func TestLargeFilesAndFolders(t *testing.T) {
	_, d, p, _ := filesHost(t)
	for name, text := range map[string]string{
		"angles":  strings.Repeat("<>&", files.MaxSize/3+100),
		"control": strings.Repeat("\x01\r\n\"", files.MaxSize/4),
		"invalid": strings.Repeat("\xffa", files.MaxSize/2),
		"umlauts": strings.Repeat("ä€", files.MaxSize/5+100),
	} {
		write(t, filepath.Join(p.Path, name), text)
		file, got := d.readFile(p.ID, name, false)
		here, err := localfiles.Read(p.Path, name, false)
		if err != nil || got != here.Text || file.Size != int64(len(text)) || file.Truncated != here.Truncated || file.Replaced != here.Replaced {
			t.Errorf("%s: %v, %d bytes of %d, %+v", name, err, len(got), len(here.Text), file)
		}
	}
	// Names that take six bytes each in JSON.
	long := strings.Repeat("&", 200)
	for i := range 1500 {
		write(t, filepath.Join(p.Path, "many", long+strings.Repeat("x", i%40)+"-"+string(rune('a'+i/40%26))+string(rune('a'+i/1040))), "")
	}
	list := d.listFiles(p.ID, "many")
	here, err := localfiles.List(p.Path, "many")
	if err != nil || len(here.Entries) < 1000 || !slices.Equal(list.Entries, here.Entries) {
		t.Error(err, len(list.Entries), len(here.Entries))
	}
}

func TestSecretFilesNeedReveal(t *testing.T) {
	_, d, p, _ := filesHost(t)
	const secret = "TOKEN=very-secret-token"
	write(t, filepath.Join(p.Path, ".env"), secret)
	for _, args := range []api.ReadFileArgs{{ProjectID: p.ID, Path: ".env"}, {ProjectID: p.ID, Path: ".env", Reveal: false}} {
		body, e := d.body(api.FilesRead, args)
		var start api.FileStart
		if e != nil || json.Unmarshal(body, &start) != nil || !start.Secret || start.Text != "" || len(start.Data) != 0 || start.Next != 0 {
			t.Errorf("%v %s", e, body)
		}
		if bytes.Contains(body, []byte("very-secret")) {
			t.Error("the secret was sent")
		}
	}
	if file, text := d.readFile(p.ID, ".env", true); !file.Secret || text != secret {
		t.Errorf("%+v %q", file, text)
	}
}

// No path leads outside of the project, and no answer says what is there.
func TestFilesStayInTheProject(t *testing.T) {
	a, d, p, _ := filesHost(t)
	outside := t.TempDir()
	write(t, filepath.Join(outside, "found"), "from outside")
	write(t, filepath.Join(p.Path, "a.txt"), "hello")

	var bad []string
	bad = append(bad, "..", "../found", "a.txt/../../found", "/etc/passwd", "a\x00b", strings.Repeat("a/", 3000)+"a")
	bad = append(bad, filepath.ToSlash(filepath.Join(outside, "found")))
	if runtime.GOOS == "windows" {
		bad = append(bad, `..\found`, `C:\Windows\win.ini`, `\\server\share\a`, "NUL", "a.txt.")
	}
	ask := func(path string) []*api.Error {
		t.Helper()
		var out []*api.Error
		for op, args := range map[string]any{
			api.FilesList: api.FilesArgs{ProjectID: p.ID, Path: path},
			api.FilesRead: api.ReadFileArgs{ProjectID: p.ID, Path: path, Reveal: true},
		} {
			body, e := d.body(op, args)
			if e == nil {
				t.Errorf("%s %q: %s", op, path, body)
				continue
			}
			if strings.Contains(e.Message, p.Path) || strings.Contains(e.Message, outside) || strings.Contains(e.Message, "found") {
				t.Errorf("%s %q says %q", op, path, e.Message)
			}
			out = append(out, e)
		}
		return out
	}
	for _, path := range bad {
		for _, e := range ask(path) {
			if e.Message != files.ErrPath.Error() {
				t.Errorf("%q: %q", path, e.Message)
			}
		}
	}
	// Inside, what is not there is not found.
	for _, e := range ask("src/gone") {
		if e.Code != api.NotFound || e.Message != errNoSuchFile.Message {
			t.Errorf("%+v", e)
		}
	}

	t.Run("links", func(t *testing.T) {
		// The same answer for what is outside, whether it is there or not.
		for name, target := range map[string]string{
			"there": filepath.Join(outside, "found"), "not-there": filepath.Join(outside, "nothing"),
		} {
			link(t, target, filepath.Join(p.Path, name))
			relative, err := filepath.Rel(p.Path, target)
			if err != nil {
				t.Fatal(err)
			}
			link(t, relative, filepath.Join(p.Path, name+"-relative"))
		}
		link(t, outside, filepath.Join(p.Path, "folder"))
		for _, path := range []string{"there", "not-there", "there-relative", "not-there-relative", "folder", "folder/found", "folder/nothing"} {
			for _, e := range ask(path) {
				if e.Code != api.Failed || e.Message != files.ErrPath.Error() {
					t.Errorf("%q: %+v", path, e)
				}
			}
		}
		// An absolute link is refused also if it leads into the project, and a relative one there is not.
		link(t, filepath.Join(p.Path, "a.txt"), filepath.Join(p.Path, "absolute"))
		for _, e := range ask("absolute") {
			if e.Message != files.ErrPath.Error() {
				t.Errorf("%+v", e)
			}
		}
		link(t, "a.txt", filepath.Join(p.Path, "inside"))
		if file, text := d.readFile(p.ID, "inside", false); text != "hello" || file.LinkedTo != "a.txt" {
			t.Errorf("%+v %q", file, text)
		}

		var there []bool
		d.must(api.FilesExist, api.FilesExistArgs{ProjectID: p.ID, Paths: []string{"there", "not-there", "folder/found"}}, &there)
		if !slices.Equal(there, []bool{false, false, false}) {
			t.Error(there)
		}
	})

	// An unknown project, and a folder that is gone, say nothing about this computer.
	for _, id := range []string{"", "nothing", p.Path} {
		if _, e := d.body(api.FilesList, api.FilesArgs{ProjectID: id}); e == nil || e.Code != api.NotFound || e.Message != errNoSuchProject.Message {
			t.Errorf("%q: %+v", id, e)
		}
	}
	gone, err := a.manager.CreateProject("gone", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone.Path); err != nil {
		t.Fatal(err)
	}
	for op, args := range map[string]any{
		api.FilesList:  api.FilesArgs{ProjectID: gone.ID},
		api.FilesRead:  api.ReadFileArgs{ProjectID: gone.ID, Path: "a"},
		api.FilesExist: api.FilesExistArgs{ProjectID: gone.ID, Paths: []string{"a"}},
	} {
		if _, e := d.body(op, args); e == nil || e.Code != api.NotFound || e.Message != errFolderGone.Message {
			t.Errorf("%s: %+v", op, e)
		}
	}
}

// The folder with the browser profiles of FoxTerm stays hidden, also in a project.
func TestHiddenFolderStaysHidden(t *testing.T) {
	_, d, p, _ := filesHost(t)
	profiles := filepath.Join(p.Path, "data", "browser")
	write(t, filepath.Join(profiles, "Cookies"), "login")
	localfiles.Hide(profiles)
	for op, args := range map[string]any{
		api.FilesList: api.FilesArgs{ProjectID: p.ID, Path: "data/browser"},
		api.FilesRead: api.ReadFileArgs{ProjectID: p.ID, Path: "data/browser/Cookies", Reveal: true},
	} {
		if body, e := d.body(op, args); e == nil || e.Message != files.ErrHidden.Error() {
			t.Errorf("%s: %v %s", op, e, body)
		}
	}
	var there []bool
	d.must(api.FilesExist, api.FilesExistArgs{ProjectID: p.ID, Paths: []string{"data/browser/Cookies"}}, &there)
	if !slices.Equal(there, []bool{false}) {
		t.Error(there)
	}
}

// Without the right, and on a connection for ports, nothing is read. There is no operation for agents.
func TestFilesAreOnlyForTheOwner(t *testing.T) {
	a, _, p, info := filesHost(t)
	write(t, filepath.Join(p.Path, "a.txt"), "hello")
	a.allow(info, access.AgentsAll)
	all := a.everything(p, "")
	ops := []string{api.FilesList, api.FilesRead, api.FilesMore, api.FilesExist}

	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Other"); err != nil {
		t.Fatal(err)
	}
	d := a.connect(key)
	for _, op := range ops {
		// Agents have no operation with these names, also where they may do all that they can.
		if err := d.call(access.AgentPrefix+op, all[op], nil); err == nil || err.Code != api.NoRight && err.Code != api.AgentsOff {
			t.Errorf("agent-%s: %+v", op, err)
		}
	}
	for _, op := range ops {
		if err := a.access.Can(info.ID, access.AgentPrefix+op); err == nil {
			t.Error("agents may", op)
		}
	}
	ports := a.connectAs(key, api.PortsHello("client-1"))
	for _, op := range ops {
		if err := ports.call(op, all[op], nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s for ports: %+v", op, err)
		}
	}
	// Removed while it reads: the rest is not sent.
	write(t, filepath.Join(p.Path, "large"), strings.Repeat("x", 3*filePiece))
	var start api.FileStart
	d.must(api.FilesRead, api.ReadFileArgs{ProjectID: p.ID, Path: "large"}, &start)
	if err := a.server.Remove(access.DeviceID(key.Public().(ed25519.PublicKey))); err != nil {
		t.Fatal(err)
	}
	if err := d.call(api.FilesMore, api.MoreArgs{Next: start.Next}, nil); err == nil {
		t.Error("the rest was sent to a removed device")
	}
}

func TestFilesHaveLimitsPerDevice(t *testing.T) {
	a, d, p, info := filesHost(t)
	write(t, filepath.Join(p.Path, "large"), strings.Repeat("x", 3*filePiece))
	start := func(d *device) uint64 {
		t.Helper()
		var start api.FileStart
		d.must(api.FilesRead, api.ReadFileArgs{ProjectID: p.ID, Path: "large"}, &start)
		if start.Next == 0 {
			t.Fatal("no more pieces")
		}
		return start.Next
	}
	kept := func() int {
		a.server.mu.Lock()
		defer a.server.mu.Unlock()
		n := 0
		for _, f := range a.server.files {
			n += len(f.rests)
		}
		return n
	}

	// Only the newest answers are kept, and each only for its connection.
	var numbers []uint64
	for range maxFileRests + 1 {
		numbers = append(numbers, start(d))
	}
	if kept() != maxFileRests {
		t.Error(kept(), "are kept")
	}
	if err := d.call(api.FilesMore, api.MoreArgs{Next: numbers[0]}, nil); err == nil || err.Message != errNoFileRest.Message {
		t.Errorf("%+v", err)
	}
	other, _ := a.approved("Other")
	if err := other.call(api.FilesMore, api.MoreArgs{Next: numbers[1]}, nil); err == nil || err.Message != errNoFileRest.Message {
		t.Errorf("another device: %+v", err)
	}
	second := a.connect(newKey(t))
	if err := second.call(api.FilesMore, api.MoreArgs{Next: numbers[1]}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Errorf("a stranger: %+v", err)
	}
	var next api.FilePart
	d.must(api.FilesMore, api.MoreArgs{Next: numbers[1]}, &next)
	if len(next.Data) != filePiece {
		t.Error(len(next.Data))
	}

	// Operations that run for a long time take all places of the device, and of no other.
	running := a.server.deviceFiles(info.ID).running
	for range maxFileCalls {
		running <- struct{}{}
	}
	if err := d.call(api.FilesList, api.FilesArgs{ProjectID: p.ID}, nil); err == nil || err.Code != api.Busy {
		t.Errorf("%+v", err)
	}
	d.must(api.Ping, nil, nil) // the rest is not kept waiting
	other.listFiles(p.ID, "")
	for range maxFileCalls {
		<-running
	}
	d.listFiles(p.ID, "")

	// What is left is forgotten with the connection.
	d.tls.NetConn().Close()
	eventually(t, "nothing is kept", func() bool { return kept() == 0 })
}

func TestFilesInTheLog(t *testing.T) {
	a, d, p, _ := filesHost(t)
	write(t, filepath.Join(p.Path, "secret-name.env"), "very-secret-token")
	d.readFile(p.ID, "secret-name.env", true)
	d.listFiles(p.ID, "")
	d.body(api.FilesRead, api.ReadFileArgs{ProjectID: p.ID, Path: "other-name"})
	log := a.log()
	if n := len(slices.DeleteFunc(slices.Clone(log), func(s string) bool { return !strings.HasPrefix(s, "files=") })); n != 1 || !slices.Contains(log, "files=ok Laptop work") {
		t.Error(log)
	}
	text, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, never := range []string{"secret-name", "very-secret", "other-name"} {
		if bytes.Contains(text, []byte(never)) {
			t.Error("the log has", never)
		}
	}
}
