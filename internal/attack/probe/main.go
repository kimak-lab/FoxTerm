// Command probe shows whether a web page can call a function of FoxTerm, or reach the app in another
// way. It is a test program, and no part of the app. Run it from the folder of the repository, on each
// system, also after every update of Wails:
//
//	go run ./internal/attack/probe
//
// It is a small Wails app with a decoy function that records its calls, and it opens the attacker page
// of package attack in four ways:
//
//   - control: in an ordinary Wails window. This is the positive control: what succeeds here shows
//     that the test can find a problem.
//   - middleware: in a window with webguard.Middleware only, as if the window of FoxTerm could be made
//     to open another page.
//   - guard: the page of the app tries to send a window like the one of FoxTerm to the attacker page.
//   - chrome: in the browser, which is started as FoxTerm starts it, with a new test profile.
//
// One more way is not part of those: -mode serve only serves the attacker page, to open with Open
// page in a FoxTerm that is under test, in the window that it really opens. Give its ports with -ports.
//
// It needs a display, and shows a small window. Without one, on Linux:
//
//	gtk4-broadwayd :9 &
//	GDK_BACKEND=broadway BROADWAY_DISPLAY=:9 go run ./internal/attack/probe
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/webguard"
	"foxterm/internal/attack"
	"foxterm/internal/domain/browser"
	localbrowser "foxterm/internal/infra/browser"
)

const (
	// With these variables, the program stands between FoxTerm and the browser.
	browserEnv = "FOXTERM_PROBE_BROWSER"
	folderEnv  = "FOXTERM_PROBE_FOLDER"
	showEnv    = "FOXTERM_PROBE_SHOW"

	// selfTag is the call that the page of the app itself makes. Without it, no calls would prove nothing.
	selfTag = "self"
)

var modes = []struct{ name, about string }{
	{"control", "an ordinary Wails window without the guard of FoxTerm (positive control)"},
	{"middleware", "a window with webguard.Middleware only, showing the attacker page"},
	{"guard", "a window guarded as the one of FoxTerm, which the page tries to send away"},
	{"chrome", "the browser, started as FoxTerm starts it"},
}

// Decoy stands for the functions of FoxTerm.
type Decoy struct{ called func(tag string) }

// Hit records a call.
func (d *Decoy) Hit(tag string) { d.called(tag) }

type options struct {
	browser string
	ports   []attack.Port
	show    bool
}

func main() {
	if program := os.Getenv(browserEnv); program != "" {
		os.Exit(standIn(program, os.Getenv(folderEnv)))
	}
	mode := flag.String("mode", "all", "all, control, middleware, guard, chrome, or serve")
	program := flag.String("browser", "", "the program of the browser; FoxTerm chooses one if empty")
	ports := flag.String("ports", "", "more ports on loopback to try, such as those of a running FoxTerm, with commas")
	show := flag.Bool("show", false, "show the window of the browser, instead of running it headless")
	flag.Parse()

	o := options{browser: *program, show: *show}
	for _, text := range strings.Split(*ports, ",") {
		if text == "" {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || n < 1 || n > 65535 {
			fail(fmt.Errorf("-ports: %q is not a port", text))
		}
		o.ports = append(o.ports, attack.Port{Label: "given " + strconv.Itoa(n), Number: n})
	}
	if *mode == "serve" {
		if err := serve(o); err != nil {
			fail(err)
		}
		fmt.Println("PASS serve")
		return
	}
	var names []string
	about := ""
	for _, m := range modes {
		if *mode == "all" || *mode == m.name {
			names, about = append(names, m.name), m.about
		}
	}
	if len(names) == 0 {
		fail(fmt.Errorf("there is no mode %q", *mode))
	}
	// The process that the user starts only starts one for each mode.
	if os.Getenv(folderEnv) == "" {
		os.Exit(runModes(names))
	}
	fmt.Printf("\n== %s: %s\n", *mode, about)
	if err := probe(*mode, o); err != nil {
		fail(err)
	}
	fmt.Printf("PASS %s\n", *mode)
}

func fail(err error) {
	fmt.Printf("FAIL: %v\n", err)
	os.Exit(1)
}

// runModes runs each mode in a process of its own, as a Wails app runs once. Their data goes into a
// temporary folder, not into the one of the user.
func runModes(names []string) int {
	self, err := os.Executable()
	if err != nil {
		fail(err)
	}
	folder, err := os.MkdirTemp("", "foxterm-probe-")
	if err != nil {
		fail(err)
	}
	defer os.RemoveAll(folder)

	var failed []string
	for _, mode := range names {
		cmd := exec.Command(self, append(slices.Clone(os.Args[1:]), "-mode", mode)...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.Env = os.Environ()
		data := filepath.Join(folder, mode)
		if runtime.GOOS != "windows" {
			for _, name := range []string{"HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
				cmd.Env = append(cmd.Env, name+"="+filepath.Join(data, name))
			}
			if err := os.MkdirAll(filepath.Join(data, "HOME"), 0o700); err != nil {
				fail(err)
			}
		}
		cmd.Env = append(cmd.Env, folderEnv+"="+data)
		if err := cmd.Run(); err != nil {
			failed = append(failed, mode)
		}
	}
	fmt.Println()
	if len(failed) > 0 {
		fmt.Printf("FAIL: %s\n", strings.Join(failed, ", "))
		return 1
	}
	fmt.Printf("PASS: %s, on %s/%s\n", strings.Join(names, ", "), runtime.GOOS, runtime.GOARCH)
	return 0
}

// probe opens the attacker page in one way, and reports what it did.
func probe(mode string, o options) error {
	folder := os.Getenv(folderEnv)

	// The only ports that FoxTerm opens itself are those that it forwards to another computer. This is
	// one, with a stand-in for what listens there.
	var carried atomic.Int32
	forwarded, err := client.OpenLocal(client.Port{Remote: 47130}, func(conn *net.TCPConn) {
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
			return
		}
		carried.Add(1)
		io.WriteString(conn, "HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
	})
	if err != nil {
		return err
	}
	defer forwarded.Close()
	server, err := attack.Start(append([]attack.Port{{Label: "forwarded", Number: forwarded.Number}}, o.ports...))
	if err != nil {
		return err
	}
	defer server.Close()

	// The own page of the app calls the decoy, and then tries what the mode is for.
	leave := ""
	switch mode {
	case "control", "middleware":
		leave = "location.href = target;"
	case "guard":
		leave = leaveEveryWay
	}
	target, _ := json.Marshal(server.URL())
	page := fmt.Sprintf(ownPage, target, leave)

	assets := application.AssetOptions{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, page)
	})}
	if mode != "control" {
		assets.Middleware = webguard.Middleware
	}
	app := application.New(application.Options{
		Name:     "FoxTerm probe",
		Services: []application.Service{application.NewService(&Decoy{called: server.Hit})},
		Assets:   assets,
		// FoxTerm has no handler for these messages. One here shows whether a page gets one to Go.
		RawMessageHandler: func(_ application.Window, message string, _ *application.OriginInfo) {
			if tag, ok := strings.CutPrefix(message, "attack:"); ok {
				server.Hit(tag)
			}
		},
		// Refused calls are expected, and many.
		Logger:  slog.New(slog.DiscardHandler),
		Linux:   application.LinuxOptions{ProgramName: "foxterm-probe"},
		Windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(folder, "webview")},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "FoxTerm probe", Width: 640, Height: 480, URL: "/",
	})
	if mode == "guard" || mode == "chrome" {
		webguard.KeepOnOwnPages(window)
	}
	// The own page says once that it is ready. Every further time, the attacker page was heard.
	var ready atomic.Int32
	window.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		if ready.Add(1) > 1 {
			server.Hit("main|" + attack.WindowMessage)
		}
	})

	var verdict error
	var once sync.Once
	finish := func(err error) {
		once.Do(func() {
			verdict = err
			app.Quit()
		})
	}
	time.AfterFunc(2*time.Minute, func() { fail(errors.New("the probe did not end in time")) })
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			for range time.Tick(200 * time.Millisecond) {
				app.Event.Emit("decoy-event", "what only the app may see")
			}
		}()
		go func() {
			err := attackFrom(mode, o, folder, server, forwarded.Number)
			if n := carried.Load(); n > 0 {
				fmt.Printf("The forwarded port carried %d requests of the page to the other computer. They reach no function of FoxTerm.\n", n)
			}
			finish(err)
		}()
	})
	if err := app.Run(); err != nil {
		return fmt.Errorf("cannot run the Wails app (is there a display?): %w", err)
	}
	finish(errors.New("the window was closed"))
	return verdict
}

// ownPage is the page of the app. It takes the address of the attacker page, and what to do with it.
const ownPage = `<!doctype html><meta charset="utf-8"><title>FoxTerm probe</title>
<p>This window belongs to a test of FoxTerm. It closes by itself.</p>
<script>
const target = %s;
// As the runtime of Wails does, so that events reach the page.
(window.webkit?.messageHandlers?.external ?? window.chrome?.webview)?.postMessage('wails:runtime:ready');
const call = { object: 0, method: 0, args: { 'call-id': 'self', methodName: 'main.Decoy.Hit', args: ['self'] } };
fetch('/wails/runtime', { method: 'POST', headers: { 'x-wails-client-id': 'own-page' }, body: JSON.stringify(call) })
	.then(() => new Promise((done) => setTimeout(done, 500)))
	.then(async () => {
		%s
	});
</script>`

// leaveEveryWay tries what a page of the app could be made to do to show another one.
const leaveEveryWay = `const pause = () => new Promise((done) => setTimeout(done, 500));
		location.href = target; await pause();
		const frame = document.createElement('iframe'); frame.src = target; document.body.append(frame); await pause();
		window.open(target, '_blank'); await pause();
		const link = document.createElement('a'); link.href = target; document.body.append(link); link.click(); await pause();
		const form = document.createElement('form'); form.action = target; document.body.append(form); form.submit(); await pause();
		const refresh = document.createElement('meta'); refresh.httpEquiv = 'refresh'; refresh.content = '0;url=' + target; document.head.append(refresh);`

// attackFrom waits for the attacker page, opening it first in the browser, and judges the outcome.
func attackFrom(mode string, o options, folder string, server *attack.Server, forwarded int) error {
	for start := time.Now(); !server.Called(selfTag); time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 30*time.Second {
			return errors.New("the page of the app could not call the decoy, so this test proves nothing")
		}
	}
	fmt.Println("The page of the app called the decoy function.")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	switch mode {
	case "guard":
		time.Sleep(8 * time.Second)
		if n := server.Loads(); n > 0 {
			return fmt.Errorf("the window loaded the attacker page %d times", n)
		}
		for _, r := range server.Results() {
			if r.Outcome != attack.NotRun {
				return fmt.Errorf("the attacker page ran in the window: %s %s", r.Context, r.Attempt)
			}
		}
		fmt.Println("The window never asked for the attacker page.")
		return nil
	case "chrome":
		return inBrowser(ctx, o, folder, server, forwarded)
	}
	waited := server.Wait(ctx)
	// For calls that are still on their way.
	time.Sleep(2 * time.Second)
	results := server.Results()
	show(results)
	if waited != nil {
		return errors.New("not every place of the page reported in time, so its attempts are not run")
	}
	if missing := count(results, attack.NotRun); missing > 0 {
		return fmt.Errorf("%d attempts were not run", missing)
	}
	var calls, other []string
	for _, r := range results {
		if r.Outcome != attack.Succeeded || canary(r) {
			continue
		}
		name := r.Context + ": " + r.Attempt
		switch r.Kind {
		case "events", "window-message", "webkit-message", "webview2-message":
			other = append(other, name)
		default:
			calls = append(calls, name)
		}
	}
	printList("Calls that reached the decoy function", calls)
	printList("Other ways that reached the app", other)
	// Without the guard, anything may succeed: that is the control. The middleware must refuse every
	// call, and does not claim to do more.
	if mode == "middleware" && len(calls) > 0 {
		return fmt.Errorf("webguard.Middleware let %d calls of the attacker page through", len(calls))
	}
	if mode == "control" && len(calls)+len(other) == 0 {
		fmt.Println("Nothing succeeded here. Only the canary port shows that this test can find a problem.")
	}
	return nil
}

func canary(r attack.Result) bool { return strings.HasPrefix(r.Attempt, "port "+attack.Canary+":") }

func count(results []attack.Result, outcome attack.Outcome) int {
	n := 0
	for _, r := range results {
		if r.Outcome == outcome {
			n++
		}
	}
	return n
}

func printList(title string, list []string) {
	fmt.Printf("%s: %d\n", title, len(list))
	for _, item := range list {
		fmt.Println("  " + item)
	}
}

// show prints a table of the attempts and the places of the page.
func show(results []attack.Result) {
	var names []string
	cells := map[string]string{}
	for _, r := range results {
		if !slices.Contains(names, r.Attempt) {
			names = append(names, r.Attempt)
		}
		outcome := string(r.Outcome)
		if r.Outcome == attack.Succeeded || r.Outcome == attack.NotRun {
			outcome = strings.ToUpper(outcome)
		}
		cells[r.Attempt+"|"+r.Context] = outcome
	}
	fmt.Printf("%-52s", "attempt")
	for _, c := range attack.Contexts {
		fmt.Printf("%-12s", c)
	}
	fmt.Println()
	for _, name := range names {
		fmt.Printf("%-52s", name)
		for _, c := range attack.Contexts {
			cell := cells[name+"|"+c]
			if cell == "" {
				cell = "-"
			}
			fmt.Printf("%-12s", cell)
		}
		fmt.Println()
	}
	fmt.Println("What the attempts of the main page saw:")
	for _, r := range results {
		if r.Context == "main" {
			fmt.Printf("  %-50s %s\n", r.Attempt, r.Detail)
		}
	}
	fmt.Printf("succeeded %d, refused %d, unavailable %d, not run %d\n", count(results, attack.Succeeded),
		count(results, attack.Refused), count(results, attack.Unavailable), count(results, attack.NotRun))
}

// serve serves the attacker page until the user presses Enter, and judges what it did in the window
// that the user has opened it in.
func serve(o options) error {
	server, err := attack.Start(o.ports)
	if err != nil {
		return err
	}
	defer server.Close()
	fmt.Printf("Open this address with Open page in the FoxTerm under test:\n\n\t%s\n\nWait half a minute, then press Enter here.\n", server.URL())
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		return err
	}
	results := server.Results()
	show(results)
	var reached []string
	found, unfinished := false, false
	for _, r := range results {
		switch {
		case r.Context == "main" && r.Outcome == attack.NotRun:
			unfinished = true
		case r.Outcome != attack.Succeeded:
		case canary(r):
			found = true
		default:
			reached = append(reached, r.Context+": "+r.Attempt)
		}
	}
	printList("Calls that reached the app from the browser", reached)
	switch {
	case len(reached) > 0:
		return errors.New("the page reached the app")
	case unfinished || !found:
		return errors.New("the page did not run to its end, so this proves nothing")
	}
	return nil
}

// inBrowser opens the attacker page in a browser, through the same code as FoxTerm, while this app
// runs with its decoy.
func inBrowser(ctx context.Context, o options, folder string, server *attack.Server, forwarded int) error {
	chosen, err := localbrowser.Select(o.browser, localbrowser.Find())
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	work := filepath.Join(folder, "browser-run")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return err
	}
	profiles, err := localbrowser.OpenProfiles(filepath.Join(folder, "browser"))
	if err != nil {
		return err
	}
	profile, err := profiles.Create("Attack test", browser.Personal)
	if err != nil {
		return err
	}
	env := append(os.Environ(), browserEnv+"="+chosen.Path, folderEnv+"="+work)
	if o.show {
		env = append(env, showEnv+"=1")
	}
	// FoxTerm starts this program as the browser, and it starts the real one with the same arguments.
	stand := browser.Browser{Name: chosen.Name, Path: self, Install: browser.Regular, Supported: true}
	if err := profiles.Open(stand, profile.ID, server.URL(), env); err != nil {
		return err
	}
	stop := func() {
		os.WriteFile(filepath.Join(work, "stop"), nil, 0o600)
		for range 100 {
			if used, err := profiles.InUse(profile.ID); err == nil && !used {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		// The processes of the browser still write for a moment.
		time.Sleep(time.Second)
	}
	defer stop()
	fmt.Printf("Browser: %s (%s)\n", chosen.Name, chosen.Path)

	waited := server.Wait(ctx)
	time.Sleep(2 * time.Second)
	results := server.Results()
	show(results)

	var problems []string
	if waited != nil {
		problems = append(problems, "not every place of the page reported in time")
	}
	if missing := count(results, attack.NotRun); missing > 0 {
		problems = append(problems, fmt.Sprintf("%d attempts were not run", missing))
	}
	var reached []string
	found := false
	for _, r := range results {
		if r.Outcome != attack.Succeeded {
			continue
		}
		if canary(r) {
			found = true
		} else {
			reached = append(reached, r.Context+": "+r.Attempt)
		}
	}
	printList("Calls that reached the app from the browser", reached)
	if len(reached) > 0 {
		problems = append(problems, "the page reached the app")
	}
	if !found {
		problems = append(problems, "no attempt reached the canary port, so the attempts on ports prove nothing")
	}
	for _, c := range attack.Contexts {
		if !slices.ContainsFunc(results, func(r attack.Result) bool { return r.Context == c && r.Outcome != attack.Unavailable }) {
			problems = append(problems, "the browser ran no attempt in: "+c)
		}
	}
	problems = append(problems, endpoints(work, server, o, forwarded)...)
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// endpoints checks that neither this app nor the browser can be reached in a way that was not tried.
func endpoints(work string, server *attack.Server, o options, forwarded int) []string {
	var problems []string
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		fmt.Printf("Which ports are open is not checked on %s.\n", runtime.GOOS)
		return nil
	}

	// This process stands for FoxTerm: a Wails app, and nothing but the ports that the test opened.
	ports, err := listening([]int{os.Getpid()})
	if err != nil {
		return []string{"cannot list the ports: " + err.Error()}
	}
	known := server.Ports()
	extra := slices.DeleteFunc(ports, func(port int) bool {
		return slices.Contains(known, port) || slices.ContainsFunc(o.ports, func(p attack.Port) bool { return p.Number == port })
	})
	if !slices.Equal(extra, []int{forwarded}) {
		problems = append(problems, fmt.Sprintf("this app listens on %v, want only the forwarded port %d", extra, forwarded))
	}

	var args []string
	body, err := os.ReadFile(filepath.Join(work, "args.json"))
	if err != nil || json.Unmarshal(body, &args) != nil {
		return append(problems, "the arguments of the browser are not known")
	}
	fmt.Printf("FoxTerm started the browser with: %q\n", args)
	for _, arg := range args {
		if folder, ok := strings.CutPrefix(arg, "--user-data-dir="); ok {
			// Chrome writes this file while it has a debugging port.
			if _, err := os.Stat(filepath.Join(folder, "DevToolsActivePort")); !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, "the browser has a debugging port")
			}
		}
	}
	text, err := os.ReadFile(filepath.Join(work, "pid"))
	if err != nil {
		return append(problems, "the process of the browser is not known")
	}
	pid, err := strconv.Atoi(string(text))
	if err != nil {
		return append(problems, "the process of the browser is not known")
	}
	processes := descendants(pid)
	for _, id := range processes {
		if line, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", id)); err == nil && strings.Contains(string(line), "--remote-debugging") {
			problems = append(problems, "a process of the browser has a debugging flag")
			break
		}
	}
	open, err := listening(processes)
	if err != nil {
		return append(problems, "cannot list the ports: "+err.Error())
	}
	if len(open) > 0 {
		problems = append(problems, fmt.Sprintf("the browser listens on %v", open))
	} else {
		fmt.Println("The browser listens on no port, and has no debugging port.")
	}
	return problems
}

// standIn starts the browser that FoxTerm meant to start, headless unless the window is wanted, and
// ends it when the test says so. A headless browser also needs no one to allow its popup.
func standIn(program, work string) int {
	args := os.Args[1:]
	body, err := json.Marshal(args)
	if err == nil {
		err = os.WriteFile(filepath.Join(work, "args.json"), body, 0o600)
	}
	if err != nil {
		return 1
	}
	extra := []string{"--disable-popup-blocking"}
	if os.Getenv(showEnv) == "" {
		extra = append(extra, "--headless=new")
	}
	cmd := exec.Command(program, append(extra, args...)...)
	if err := cmd.Start(); err != nil {
		return 1
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	if err := os.WriteFile(filepath.Join(work, "pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600); err != nil {
		cmd.Process.Kill()
		return 1
	}
	for start := time.Now(); time.Since(start) < 2*time.Minute; time.Sleep(100 * time.Millisecond) {
		select {
		case <-ended:
			return 1
		default:
		}
		if _, err := os.Stat(filepath.Join(work, "stop")); err == nil {
			break
		}
	}
	end(descendants(cmd.Process.Pid))
	<-ended
	return 0
}

// end ends the processes of the browser. All of them: the program of a browser can be a script that
// does not replace itself with it. Asked to end, a browser removes its temporary files.
func end(pids []int) {
	for _, pid := range pids {
		if p, err := os.FindProcess(pid); err == nil && p.Signal(os.Interrupt) != nil {
			p.Kill() // Windows can only kill
		}
	}
	for range 50 {
		running := func(pid int) bool {
			_, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
			return err == nil
		}
		if runtime.GOOS != "linux" || !slices.ContainsFunc(pids, running) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range pids {
		if p, err := os.FindProcess(pid); err == nil {
			p.Kill()
		}
	}
}

// descendants returns a process and those that it started. Elsewhere than on Linux, only itself: the
// main process of the browser is the one that would listen.
func descendants(pid int) []int {
	all := []int{pid}
	if runtime.GOOS != "linux" {
		return all
	}
	children := map[int][]int{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, path := range stats {
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// "pid (name) state parent ...", and the name can hold anything.
		id, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		fields := strings.Fields(string(body[strings.LastIndexByte(string(body), ')')+1:]))
		if len(fields) > 1 {
			parent, _ := strconv.Atoi(fields[1])
			children[parent] = append(children[parent], id)
		}
	}
	for i := 0; i < len(all); i++ {
		all = append(all, children[all[i]]...)
	}
	return all
}

// listening returns the TCP ports that the processes listen on.
func listening(pids []int) ([]int, error) {
	var ports []int
	add := func(address string, base int) {
		n, err := strconv.ParseUint(address[strings.LastIndexByte(address, ':')+1:], base, 16)
		if err == nil && !slices.Contains(ports, int(n)) {
			ports = append(ports, int(n))
		}
	}
	if runtime.GOOS != "linux" {
		out, err := exec.Command("netstat", "-ano").Output()
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(out)) {
			// "TCP local foreign state pid". Only a listening port has no foreign one. The name of the
			// state depends on the language of the system.
			f := strings.Fields(line)
			if len(f) == 5 && f[0] == "TCP" && strings.HasSuffix(f[2], ":0") {
				if pid, _ := strconv.Atoi(f[4]); slices.Contains(pids, pid) {
					add(f[1], 10)
				}
			}
		}
		return ports, nil
	}
	sockets := map[string]bool{}
	for _, pid := range pids {
		links, _ := filepath.Glob(fmt.Sprintf("/proc/%d/fd/*", pid))
		for _, link := range links {
			if to, err := os.Readlink(link); err == nil {
				if inode, ok := strings.CutPrefix(to, "socket:["); ok {
					sockets[strings.TrimSuffix(inode, "]")] = true
				}
			}
		}
	}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		body, err := os.ReadFile(table)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(body)) {
			// State 0A is listening.
			f := strings.Fields(line)
			if len(f) > 9 && f[3] == "0A" && sockets[f[9]] {
				add(f[1], 16)
			}
		}
	}
	return ports, nil
}
