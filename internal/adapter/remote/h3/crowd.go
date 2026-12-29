package h3

import (
	"net"
	"net/netip"
	"sync"
)

const (
	// maxNew is how many connections there can be that have not asked for anything yet that there is here, and maxNewOf
	// how many of them from one address. The others have limits of their own, see package host.
	maxNew   = 128
	maxNewOf = 32
)

// crowd counts the connections that nobody has accepted yet. Anyone in the network can open some.
type crowd struct {
	mu  sync.Mutex
	all int
	of  map[netip.Addr]int
}

// enter returns what ends the counting of a connection, which can be called more than once, or nil if there are too many.
func (c *crowd) enter(from netip.Addr) (leave func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.all >= maxNew || c.of[from] >= maxNewOf {
		return nil
	}
	if c.of == nil {
		c.of = map[netip.Addr]int{}
	}
	c.all++
	c.of[from]++
	return sync.OnceFunc(func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.all--
		if c.of[from]--; c.of[from] == 0 {
			delete(c.of, from)
		}
	})
}

// counted is a connection over TCP that leaves the crowd when it ends, or when somebody accepts it.
type counted struct {
	net.Conn
	leave func()
}

func (c *counted) Close() error {
	c.leave()
	return c.Conn.Close()
}
