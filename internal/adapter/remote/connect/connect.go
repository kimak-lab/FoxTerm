// Package connect is the program that sshd runs on the host. It passes bytes between ssh and the app,
// and does not understand them.
//
// Not tested yet: on Windows, whether a program without a console can use the streams of sshd, and
// whether it can reach the socket of an app in the desktop session. Everything that depends on that
// is in this package, in host.Listen, and in client.SSH.
package connect

import (
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
)

// timeout limits each step until the connection is open. The client gives up after 5 seconds without
// an answer from the host.
const timeout = 1500 * time.Millisecond

type Options struct {
	// App and Remote are the sockets of the app. Remote only exists while remote access is on.
	App    string
	Remote string
	// SSH is the value of SSH_CONNECTION.
	SSH string
	// Child and Pids are for api.Caller.
	Child bool
	Pids  []int
}

// Run connects to the app, writes one line that says how that went, and then passes bytes on until
// one side ends. It starts no app, and creates nothing.
func Run(in io.Reader, out io.Writer, o Options) error {
	conn, status := open(o)
	if conn != nil {
		defer conn.Close()
	}
	if _, err := io.WriteString(out, api.Marker+string(status)+"\n"); err != nil || conn == nil {
		return err
	}
	go func() {
		_, _ = io.Copy(conn, in)
		conn.Close()
	}()
	// Not on the goroutine of the caller, which can be locked to its thread: Wails does that to the main
	// goroutine in an init. Each time a locked goroutine goes on after waiting, threads have to be
	// switched, which made what the app sends several times slower, and typing slower too.
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(out, conn)
	}()
	// The app ends the connection. Reading in cannot be interrupted, but this process exits now.
	<-done
	return nil
}

func open(o Options) (net.Conn, api.Status) {
	conn, err := net.DialTimeout("unix", o.Remote, timeout)
	if err != nil {
		app, err := net.DialTimeout("unix", o.App, timeout)
		if err != nil {
			return nil, api.NotRunning
		}
		app.Close()
		return nil, api.Off
	}
	status := ask(conn, o)
	if status != api.OK {
		conn.Close()
		return nil, status
	}
	return conn, api.OK
}

// ask tells the app who is calling, and returns what it says.
func ask(conn net.Conn, o Options) api.Status {
	_ = conn.SetDeadline(time.Now().Add(timeout))
	defer conn.SetDeadline(time.Time{})
	caller := api.Caller{Child: o.Child, Pids: o.Pids}
	// The address and port of the client, then those of the host.
	if f := strings.Fields(o.SSH); len(f) == 4 {
		caller.From, caller.To = f[0], f[2]
	}
	line, err := json.Marshal(caller)
	if err != nil {
		return api.NotRunning
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return api.NotRunning
	}
	var status []byte
	for b := make([]byte, 1); ; status = append(status, b[0]) {
		if _, err := io.ReadFull(conn, b); err != nil {
			return api.NotRunning
		}
		if b[0] == '\n' {
			return api.Status(status)
		}
		if len(status) > 32 {
			return api.NotRunning
		}
	}
}
