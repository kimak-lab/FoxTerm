package orgserver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"foxterm/internal/infra/procenv"
	"foxterm/protocol/api"
)

const visitEnv = "FOXTERM_TEST_VISIT"

// TestMain is also the browser that the tests start as another program.
func TestMain(m *testing.M) {
	if to := os.Getenv(visitEnv); to != "" {
		res, err := http.Get(to)
		if err != nil {
			os.Exit(1)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func nobody(net.Conn) bool { return false }

func TestReceive(t *testing.T) {
	r, err := Receive(nobody)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	good := r.Redirect() + "?" + url.Values{api.ParamCode: {"CODE"}, api.ParamState: {"STATE"}}.Encode()
	type answer struct {
		code string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		c, err := r.Wait(t.Context(), "STATE")
		got <- answer{c, err}
	}()
	ask := func(method, address, host string) int {
		q, err := http.NewRequest(method, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		q.Host = host
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.Header.Get("Access-Control-Allow-Origin") != "" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Error(res.Header)
		}
		return res.StatusCode
	}
	u, _ := url.Parse(good)
	// What pages in the browser can send, also with a name of their own for this computer.
	for _, c := range []struct {
		method, address, host string
		status                int
	}{
		{"POST", good, u.Host, 404},
		{"GET", good, "evil.example:" + u.Port(), 404},
		{"GET", good, "localhost:" + u.Port(), 404},
		{"GET", "http://" + u.Host + "/", u.Host, 404},
		{"GET", r.Redirect(), u.Host, 400},
		{"GET", r.Redirect() + "?code=EVIL&state=guess", u.Host, 200},
	} {
		if s := ask(c.method, c.address, c.host); s != c.status {
			t.Error(c, s)
		}
	}
	select {
	case a := <-got:
		t.Fatal("it took", a)
	case <-time.After(50 * time.Millisecond):
	}
	if s := ask("GET", good, u.Host); s != 200 {
		t.Error(s)
	}
	if a := <-got; a.code != "CODE" || a.err != nil {
		t.Error(a)
	}
}

func TestReceiveEnds(t *testing.T) {
	r, err := Receive(nobody)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := r.Wait(ctx, "STATE"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	r.Close()
	for range 100 {
		c, err := net.Dial("tcp", strings.TrimSuffix(strings.TrimPrefix(r.Redirect(), "http://"), api.RedirectPath))
		if err != nil {
			return
		}
		c.Close()
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the port is still open")
}

// A sign-in is refused if the browser belongs to an AI session.
func TestBrowserOfAnAgent(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("which program it is cannot be found here")
	}
	for _, c := range []struct {
		name   string
		env    string
		known  bool // the app knows the process as a session
		refuse bool
	}{
		{"of the user", "", false, false},
		{"in a session", "", true, true},
		{"marked", procenv.ChildMarker + "=1", false, runtime.GOOS == "linux"},
	} {
		child := exec.Command(os.Args[0])
		started := make(chan int, 1)
		r, err := Receive(func(conn net.Conn) bool {
			pid := <-started
			return FromAgent(conn, func(p int) bool { return c.known && p == pid })
		})
		if err != nil {
			t.Fatal(err)
		}
		env := []string{visitEnv + "=" + r.Redirect() + "?code=CODE&state=STATE", c.env}
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, procenv.ChildMarker+"=") { // the tests may run in a session themselves
				env = append(env, kv)
			}
		}
		child.Env = env
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		started <- child.Process.Pid
		code, err := r.Wait(t.Context(), "STATE")
		if refused := errors.Is(err, ErrAgent); refused != c.refuse || !refused && code != "CODE" {
			// The program that runs the tests can be in a session, which is above the browser.
			if c.name == "of the user" && procenv.InChild() {
				t.Log("the tests run in an AI session")
			} else {
				t.Errorf("%s: %q, %v", c.name, code, err)
			}
		}
		_ = child.Wait()
		r.Close()
	}
}
