package client

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"
)

// MoveReason says why a port has another number on this computer than on the other one. It is empty
// if the numbers are the same.
type MoveReason string

const (
	// MovedChosen is the number that the user has chosen.
	MovedChosen MoveReason = "chosen"
	// MovedInUse is for a number that another program uses, or another port of FoxTerm.
	MovedInUse MoveReason = "in-use"
	// MovedRights is for a number below 1024 that only administrators can open.
	MovedRights MoveReason = "rights"
	// MovedReserved is for a number from 1024 that the system does not give out, as Windows does.
	MovedReserved MoveReason = "reserved"
	// MovedBlocked is for a number that browsers refuse to open.
	MovedBlocked MoveReason = "blocked"
)

const (
	// firstOpenNumber is the first number that needs no rights.
	firstOpenNumber = 1024
	lastNumber      = 65535
)

// blockedByBrowsers are the bad ports of https://fetch.spec.whatwg.org/#port-blocking.
var blockedByBrowsers = []int{
	1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 69, 77, 79, 87, 95, 101, 102,
	103, 104, 109, 110, 111, 113, 115, 117, 119, 123, 135, 137, 139, 143, 161, 179, 389, 427, 465,
	512, 513, 514, 515, 526, 530, 531, 532, 540, 548, 554, 556, 563, 587, 601, 636, 989, 990, 993,
	995, 1719, 1720, 1723, 2049, 3659, 4045, 4190, 5060, 5061, 6000, 6566, 6665, 6666, 6667, 6668,
	6669, 6679, 6697, 10080,
}

// loopback6 is a variable so that the tests can act as a computer without IPv6.
var loopback6 = net.IPv6loopback

// LocalPort is a port on this computer that is open on loopback only: on 127.0.0.1 and on ::1 with
// the same number, or only on 127.0.0.1 if the computer has no IPv6.
type LocalPort struct {
	// Number is the number on this computer.
	Number int
	// Moved says why Number differs from the one on the other computer.
	Moved MoveReason
	// Blocked is set if browsers refuse to open Number. Only the user can choose such a number.
	Blocked bool

	listeners []*net.TCPListener
	accepting sync.WaitGroup
	mu        sync.Mutex
	conns     map[*net.TCPConn]struct{}
}

// OpenLocal opens a port on this computer. It takes the number that the user has chosen, and fails
// if that is not possible. Without a choice, it takes the number of the other computer, or else the
// next one that is free.
//
// serve is called in its own goroutine for each connection, which is closed when serve returns.
func OpenLocal(port Port, serve func(*net.TCPConn)) (*LocalPort, error) {
	p := &LocalPort{conns: map[*net.TCPConn]struct{}{}}
	listeners, err := p.find(port)
	if err != nil {
		return nil, err
	}
	p.listeners = listeners
	p.Blocked = slices.Contains(blockedByBrowsers, p.Number)
	for _, l := range listeners {
		p.accepting.Go(func() { p.accept(l, serve) })
	}
	return p, nil
}

// find binds a number for port, and sets Number and Moved.
func (p *LocalPort) find(port Port) ([]*net.TCPListener, error) {
	if port.Local != 0 {
		listeners, err := bindNumber(port.Local)
		if err != nil {
			return nil, chosenError(port.Local, err)
		}
		p.Number = port.Local
		if port.Local != port.Remote {
			p.Moved = MovedChosen
		}
		return listeners, nil
	}

	number := port.Remote
	for range lastNumber {
		why := MovedBlocked
		if !slices.Contains(blockedByBrowsers, number) {
			listeners, err := bindNumber(number)
			if err == nil {
				p.Number = number
				return listeners, nil
			}
			if why = whyNot(number, err); why == "" {
				return nil, fmt.Errorf("cannot open port %d on this computer: %w", number, err)
			}
		}
		if p.Moved == "" {
			p.Moved = why
		}
		// All numbers below firstOpenNumber need the same rights.
		if why == MovedRights {
			number = firstOpenNumber
		} else if number++; number > lastNumber {
			number = firstOpenNumber
		}
	}
	return nil, fmt.Errorf("No port on this computer is free for port %d.", port.Remote)
}

// chosenError says why the number that the user has chosen cannot be opened.
func chosenError(number int, err error) error {
	switch whyNot(number, err) {
	case MovedInUse:
		return fmt.Errorf("Port %d is in use on this computer.", number)
	case MovedRights:
		return fmt.Errorf("Port %d needs administrator rights on this computer.", number)
	case MovedReserved:
		return fmt.Errorf("Port %d is reserved on this computer.", number)
	}
	return fmt.Errorf("cannot open port %d on this computer: %w", number, err)
}

// whyNot returns the reason to try another number, or "" if another number would not help.
func whyNot(number int, err error) MoveReason {
	switch {
	case errors.Is(err, errInUse):
		return MovedInUse
	case !errors.Is(err, errDenied):
		return ""
	case number < firstOpenNumber:
		return MovedRights
	}
	return MovedReserved
}

// bindNumber listens on both loopback addresses, or on none.
func bindNumber(number int) ([]*net.TCPListener, error) {
	listeners, err := bindLoopback(number)
	// Outside Linux, a program that listens on all addresses does not keep the loopback ones from
	// being bound, but it would no longer be reached. So a number that answers is in use.
	if err != nil || runtime.GOOS == "linux" {
		return listeners, err
	}
	closeListeners(listeners)
	if answers(number) {
		return nil, errInUse
	}
	return bindLoopback(number)
}

func bindLoopback(number int) ([]*net.TCPListener, error) {
	four, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: number})
	if err != nil {
		return nil, err
	}
	six, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: loopback6, Port: number})
	switch {
	case err == nil:
		return []*net.TCPListener{four, six}, nil
	case slices.ContainsFunc(errNoIPv6, func(none error) bool { return errors.Is(err, none) }):
		return []*net.TCPListener{four}, nil
	}
	four.Close()
	return nil, err
}

// answers reports whether a program accepts connections to a number on this computer.
func answers(number int) bool {
	hosts := []string{"127.0.0.1", "::1"}
	found := make(chan bool, len(hosts))
	for _, host := range hosts {
		go func() {
			// A program on loopback accepts at once. Windows takes seconds to say that none does.
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(number)), 200*time.Millisecond)
			if err == nil {
				conn.Close()
			}
			found <- err == nil
		}()
	}
	some := false
	for range hosts {
		some = <-found || some
	}
	return some
}

func closeListeners(listeners []*net.TCPListener) {
	for _, l := range listeners {
		l.Close()
	}
}

func (p *LocalPort) accept(l *net.TCPListener, serve func(*net.TCPConn)) {
	for {
		conn, err := l.AcceptTCP()
		if errors.Is(err, net.ErrClosed) {
			return
		} else if err != nil {
			// For example, too many open files. Wait for some to close.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		p.mu.Lock()
		p.conns[conn] = struct{}{}
		p.mu.Unlock()
		go func() {
			defer func() {
				p.mu.Lock()
				delete(p.conns, conn)
				p.mu.Unlock()
				conn.Close()
			}()
			serve(conn)
		}()
	}
}

// Close frees the number and breaks the connections that are still open. It does not wait for serve
// to return. It can be called more than once.
func (p *LocalPort) Close() {
	closeListeners(p.listeners)
	// No connection is added after this.
	p.accepting.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.conns {
		// Reset the connection, so that data that waits to be sent does not keep it open.
		conn.SetLinger(0)
		conn.Close()
	}
}
