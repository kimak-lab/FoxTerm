package client

import (
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func address(host string, number int) string {
	return net.JoinHostPort(host, strconv.Itoa(number))
}

// freeNumber returns a number that is free on both loopback addresses.
func freeNumber(t *testing.T) int {
	t.Helper()
	for range 20 {
		four, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		number := four.Addr().(*net.TCPAddr).Port
		six, err := net.Listen("tcp6", address("::1", number))
		four.Close()
		if err == nil {
			six.Close()
			return number
		}
	}
	t.Fatal("no number is free on both loopback addresses")
	return 0
}

// open opens a port that echoes what it gets, and closes it at the end of the test.
func open(t *testing.T, port Port) *LocalPort {
	t.Helper()
	p, err := OpenLocal(port, func(conn *net.TCPConn) { io.Copy(conn, conn) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func echoes(t *testing.T, host string, number int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address(host, number), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 5)
	if _, err := conn.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, got); err != nil || string(got) != "hello" {
		t.Fatalf("%s answered %q, %v", host, got, err)
	}
}

func free(t *testing.T, host string, number int) {
	t.Helper()
	l, err := net.Listen("tcp", address(host, number))
	if err != nil {
		t.Fatalf("%s is not free: %v", address(host, number), err)
	}
	l.Close()
}

func TestOpenLocalListensOnLoopbackOnly(t *testing.T) {
	number := freeNumber(t)
	p := open(t, Port{Remote: number})
	if p.Number != number || p.Moved != "" || p.Blocked {
		t.Fatalf("got number %d, moved %q, blocked %v", p.Number, p.Moved, p.Blocked)
	}
	echoes(t, "127.0.0.1", number)
	echoes(t, "::1", number)

	own, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range own {
		ip := a.(*net.IPNet).IP
		// A link-local address cannot be dialed without the name of its interface.
		if ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if conn, err := net.DialTimeout("tcp", address(ip.String(), number), time.Second); err == nil {
			conn.Close()
			t.Errorf("a connection to an own address of the network was accepted")
		}
	}
}

func TestNumberUsedOnOneAddress(t *testing.T) {
	for used, other := range map[string]string{"127.0.0.1": "::1", "::1": "127.0.0.1"} {
		t.Run(used, func(t *testing.T) {
			number := freeNumber(t)
			program, err := net.Listen("tcp", address(used, number))
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()

			_, err = OpenLocal(Port{Remote: 3000, Local: number}, func(*net.TCPConn) {})
			if err == nil || !strings.Contains(err.Error(), "is in use") {
				t.Fatalf("a chosen number that is used gave %v", err)
			}
			free(t, other, number)

			p := open(t, Port{Remote: number})
			if p.Number <= number || p.Moved != MovedInUse {
				t.Fatalf("got number %d, moved %q", p.Number, p.Moved)
			}
			// Nothing is left open with the number that was used on one address only.
			free(t, other, number)
			echoes(t, "127.0.0.1", p.Number)
			echoes(t, "::1", p.Number)
		})
	}
}

func TestOwnPortsDoNotShareANumber(t *testing.T) {
	number := freeNumber(t)
	first, second := open(t, Port{Remote: number}), open(t, Port{Remote: number})
	if first.Number == second.Number || second.Moved != MovedInUse {
		t.Fatalf("got numbers %d and %d, moved %q", first.Number, second.Number, second.Moved)
	}
}

func TestChosenNumber(t *testing.T) {
	number := freeNumber(t)
	p := open(t, Port{Remote: 3000, Local: number})
	if p.Number != number || p.Moved != MovedChosen {
		t.Fatalf("got number %d, moved %q", p.Number, p.Moved)
	}
	p.Close()
	p = open(t, Port{Remote: number, Local: number})
	if p.Number != number || p.Moved != "" {
		t.Fatalf("got number %d, moved %q", p.Number, p.Moved)
	}
}

func TestNumberThatNeedsRights(t *testing.T) {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 80})
	if err == nil {
		l.Close()
	}
	if !errors.Is(err, errDenied) {
		t.Skip("this user can open port 80")
	}
	p := open(t, Port{Remote: 80})
	if p.Number < 1024 || p.Moved != MovedRights {
		t.Fatalf("got number %d, moved %q", p.Number, p.Moved)
	}
	_, err = OpenLocal(Port{Remote: 80, Local: 80}, func(*net.TCPConn) {})
	if err == nil || !strings.Contains(err.Error(), "administrator rights") {
		t.Fatalf("a chosen number that needs rights gave %v", err)
	}
}

func TestNumbersThatBrowsersRefuse(t *testing.T) {
	// 6665 to 6669 are all refused.
	p := open(t, Port{Remote: 6665})
	if p.Number < 6670 || p.Moved != MovedBlocked || p.Blocked {
		t.Fatalf("got number %d, moved %q, blocked %v", p.Number, p.Moved, p.Blocked)
	}

	chosen, err := OpenLocal(Port{Remote: 3000, Local: 10080}, func(*net.TCPConn) {})
	if err != nil {
		t.Skip("port 10080 is not free:", err)
	}
	defer chosen.Close()
	if chosen.Number != 10080 || !chosen.Blocked {
		t.Fatalf("got number %d, blocked %v", chosen.Number, chosen.Blocked)
	}
}

func TestCloseBreaksConnections(t *testing.T) {
	number := freeNumber(t)
	served := make(chan error, 2)
	// One connection waits for data, and the other one sends to a program that does not read.
	p, err := OpenLocal(Port{Remote: number}, func(conn *net.TCPConn) {
		first := make([]byte, 1)
		if _, err := conn.Read(first); err != nil {
			served <- err
			return
		}
		if first[0] == 'w' {
			_, err := conn.Read(first)
			served <- err
			return
		}
		data := make([]byte, 64<<10)
		for {
			if _, err := conn.Write(data); err != nil {
				served <- err
				return
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var conns []net.Conn
	for _, say := range []string{"w", "s"} {
		conn, err := net.Dial("tcp", address("127.0.0.1", number))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if _, err := conn.Write([]byte(say)); err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
	}
	// Let the data that is not read fill the buffers.
	time.Sleep(200 * time.Millisecond)

	start := time.Now()
	p.Close()
	p.Close()
	for _, conn := range conns {
		conn.SetReadDeadline(start.Add(time.Second))
		if _, err := io.Copy(io.Discard, conn); errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal("a connection is still open after 1 second")
		}
	}
	for range conns {
		select {
		case <-served:
		case <-time.After(time.Until(start.Add(time.Second))):
			t.Fatal("serve did not return after 1 second")
		}
	}
	if conn, err := net.DialTimeout("tcp", address("127.0.0.1", number), time.Second); err == nil {
		conn.Close()
		t.Fatal("the port still accepts connections")
	}
	if again := open(t, Port{Remote: 3000, Local: number}); again.Number != number {
		t.Fatalf("got number %d", again.Number)
	}
}

func TestConnectionIsClosedAfterServe(t *testing.T) {
	p, err := OpenLocal(Port{Remote: freeNumber(t)}, func(*net.TCPConn) {})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	conn, err := net.Dial("tcp", address("127.0.0.1", p.Number))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("got %v", err)
	}
}

func TestOpenLocalWithoutIPv6(t *testing.T) {
	number := freeNumber(t)
	// An address for documentation, which no computer has, fails like ::1 without IPv6.
	before := loopback6
	loopback6 = net.ParseIP("2001:db8::1")
	defer func() { loopback6 = before }()

	p := open(t, Port{Remote: number})
	if p.Number != number || p.Moved != "" || len(p.listeners) != 1 {
		t.Fatalf("got number %d, moved %q, %d listeners", p.Number, p.Moved, len(p.listeners))
	}
	echoes(t, "127.0.0.1", number)
}

// answers is what finds a program that binding does not, outside Linux.
func TestAnswers(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1"} {
		number := freeNumber(t)
		l, err := net.Listen("tcp", address(host, number))
		if err != nil {
			t.Fatal(err)
		}
		if !answers(number) {
			t.Errorf("a program on %s does not answer", host)
		}
		l.Close()
		if answers(number) {
			t.Errorf("a closed program on %s answers", host)
		}
	}
}
