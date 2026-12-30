package client

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
)

// A computer of the user is added without an address or a code: both computers show that they belong to the same member of an
// organization, see joinOwn in package host. What a server says about the computers is only the list to choose from.

// OwnComputer is another computer of the user that can be added.
type OwnComputer struct {
	Account string `json:"account"`
	Org     string `json:"org"`
	// Organization and Name are only to show.
	Organization string `json:"organization"`
	Name         string `json:"name"`
	Device       string `json:"device"`
}

const (
	maxOwnShown = 100
	ownJoinTime = 20 * time.Second
	// maxNear is how many addresses of one computer are tried. Some can be of containers.
	maxNear = 16
)

var (
	errOwnGone   = &Error{Message: "The other computer is not in the list anymore. FoxTerm has to be open there with remote access turned on."}
	errOwnOld    = &Error{Message: "The other computer cannot be added over the internet with the version of FoxTerm that it has. Update FoxTerm there, or add it by its address."}
	errOwnOther  = &Error{Message: "Another computer has answered. Nothing was added."}
	errOwnSilent = &Error{Message: "The other computer does not answer over the internet. FoxTerm has to be open there with remote access turned on."}
)

// OwnComputers returns the computers of the user that are not in the list yet, as far as this one can tell: one that was added
// by its address is only recognized once it was reached over the internet.
func (c *Computers) OwnComputers() []OwnComputer {
	out := []OwnComputer{}
	if c.cfg.Internet == nil {
		return out
	}
	here := map[string]bool{}
	c.mu.Lock()
	for _, one := range c.clients {
		here[one.device()] = true
	}
	c.mu.Unlock()
	for _, h := range c.cfg.Internet.Hosts() {
		if !here[h.Device] && len(out) < maxOwnShown {
			out = append(out, OwnComputer{Account: h.Account, Org: h.Org, Organization: access.CleanName(h.Organization), Name: access.CleanName(h.Name), Device: h.Device})
		}
	}
	return out
}

// device returns the one that an organization knows the computer by, or "".
func (c *Client) device() string {
	if w := c.cfg.own; w != nil {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.last
	}
	return ""
}

// AddOwn adds a computer of OwnComputers, and connects to it.
func (c *Computers) AddOwn(ctx context.Context, account, org, device string) (string, error) {
	if c.cfg.Internet == nil {
		return "", errOwnGone
	}
	list := c.cfg.Internet.Hosts()
	i := slices.IndexFunc(list, func(h OrgHost) bool { return h.Account == account && h.Org == org && h.Device == device })
	if i < 0 {
		return "", errOwnGone
	}
	h := list[i]
	hosts, err := c.open()
	if err != nil {
		return "", err
	}
	key, err := c.cfg.Folder.DeviceKey()
	if err != nil {
		return "", err
	}
	theirs, err := c.cfg.Internet.join(ctx, h, key, c.cfg.App)
	if err != nil {
		return "", err
	}

	c.changing.Lock()
	defer c.changing.Unlock()
	known := hosts.List()
	next := Host{ID: newHostID(), Key: theirs, Device: h.Device}
	if i := slices.IndexFunc(known, func(o Host) bool { return o.Key.Equal(theirs) }); i >= 0 {
		// It was added by its address before, which stays, and so does what the user calls it.
		next = known[i]
		next.Device = h.Device
	} else {
		next.Name = freeName(known, h.Name)
	}
	if err := hosts.Put(next); err != nil {
		return "", err
	}
	c.stop(next.ID)
	if err := c.start(hosts, next); err != nil {
		return "", err
	}
	c.cfg.OnChange()
	return next.ID, nil
}

func freeName(list []Host, name string) string {
	if name = access.CleanName(name); name == "" {
		name = "computer"
	}
	runes, out := []rune(name), name
	for n := 2; slices.ContainsFunc(list, func(o Host) bool { return strings.EqualFold(o.Name, out) }); n++ {
		end := " (" + strconv.Itoa(n) + ")"
		out = access.CleanName(string(runes[:min(len(runes), 64-len(end))])) + end
	}
	return out
}

// join gets this computer into the list of devices of another one, and returns the key of that one.
func (n *Internet) join(ctx context.Context, h OrgHost, key ed25519.PrivateKey, app string) (ed25519.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, ownJoinTime)
	defer cancel()
	account, der, err := n.Cert(h.Account, h.Org)
	if err != nil {
		return nil, err
	}
	raw, err := n.Open(ctx, h)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("cannot reach a computer of the user through the relay: %v", err)
		}
		return nil, errOwnSilent
	}
	defer raw.Close()
	defer context.AfterFunc(ctx, func() { raw.Close() })()
	var why error
	conn, err := wire.GuestClient(ctx, raw, account, h.Org, der, func(shown []*x509.Certificate) error {
		why = n.sameMember(h, der, shown)
		return why
	})
	if why != nil {
		return nil, why
	} else if err != nil {
		return nil, errOwnSilent
	}
	mine := api.Hello(app)
	mine.Features = append(mine.Features, api.FeatureOwnJoin)
	hello, err := greet(withHello(ctx, mine), conn, app)
	if err != nil {
		if e, ok := errors.AsType[*Error](err); ok {
			return nil, e
		}
		return nil, errOwnSilent
	}
	if !slices.Contains(hello.Features, api.FeatureOwnJoin) {
		return nil, errOwnOld
	}
	name, _ := os.Hostname()
	args := api.OwnJoinArgs{Key: key.Public().(ed25519.PublicKey), Name: name}
	if args.Proof, err = conn.Vouch(key, wire.ClientSide); err != nil {
		return nil, err
	}
	body, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	const id = 1
	if err := wire.NewWriter(conn, wire.MaxToHost).JSON(api.Request{ID: id, Op: api.OwnJoin, Args: body}); err != nil {
		return nil, errOwnSilent
	}
	kind, body, err := wire.NewReader(conn, wire.MaxToClient).Next()
	var m api.Message
	if err != nil || kind != wire.JSON || json.Unmarshal(body, &m) != nil || m.ID != id {
		return nil, errOwnSilent
	}
	if m.Error != nil {
		return nil, &Error{Message: m.Error.Message}
	}
	var joined api.OwnJoined
	if json.Unmarshal(m.Result, &joined) != nil || conn.Vouched(joined.Key, wire.HostSide, joined.Proof) != nil {
		return nil, errOwnOther
	}
	return joined.Key, nil
}

// sameMember accepts only the computer that the user has chosen, and only if it belongs to the same member as this one. der is
// the certificate of this computer.
func (n *Internet) sameMember(h OrgHost, der []byte, shown []*x509.Certificate) error {
	x, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	mine, err := n.Identify(h.Org, []*x509.Certificate{x}, cert.Client)
	var theirs guests.Visitor
	if err == nil {
		theirs, err = n.Identify(h.Org, shown, cert.Host)
	}
	switch {
	case errors.Is(err, cert.ErrClock):
		return &Error{Message: "The certificate of the other computer is not valid at this time. Check the clock of both computers."}
	case errors.Is(err, guests.ErrRemoved):
		return &Error{Message: "The other computer is not in the organization anymore."}
	case errors.Is(err, guests.ErrSuspended):
		return &Error{Message: "The organization has a new key. Compare and accept it first, in Settings > Organizations."}
	case err != nil || theirs.Guest != mine.Guest || theirs.Device != h.Device:
		return errOwnOther
	}
	return nil
}

// dialNear connects to a computer of the user at the addresses that it had in its networks. In another network, they can belong to
// other computers, or to this one, so the first that has the right key wins, and nothing else is worth telling.
func dialNear(ctx context.Context, cfg Config) (*wire.Conn, error) {
	var to []netip.AddrPort
	var own []netip.Addr
	if cfg.own != nil && cfg.own.internet.Addrs != nil {
		own, _ = cfg.own.internet.Addrs() // networks of containers have the same addresses on many computers
	}
	for _, text := range cfg.Host.Nearby {
		// The host is trusted, but this computer connects only to local networks and VPNs, whatever it says.
		if a, err := netip.ParseAddrPort(text); err == nil && a.Port() > 0 && access.AllowedAddr(a.Addr()) && !slices.Contains(own, a.Addr()) && len(to) < maxNear {
			to = append(to, a)
		}
	}
	if len(to) == 0 {
		return nil, ErrNoAnswer
	}
	ctx, cancel := context.WithTimeout(ctx, OpenTimeout)
	defer cancel()
	open := cfg.OpenNear
	if open == nil {
		open = func(ctx context.Context, a netip.AddrPort) (net.Conn, error) {
			return h3.Dial(ctx, net.UDPAddrFromAddrPort(a))
		}
	}
	results := make(chan *wire.Conn, len(to))
	for _, a := range to {
		go func() {
			raw, err := open(ctx, a)
			if err != nil {
				results <- nil
				return
			}
			conn, err := wire.Client(ctx, raw, cfg.Key, wire.Pin(cfg.Host.Key))
			if err != nil {
				raw.Close()
				conn = nil
			}
			results <- conn
		}()
	}
	for left := len(to) - 1; left >= 0; left-- {
		if conn := <-results; conn != nil {
			go func() {
				for range left {
					if o := <-results; o != nil {
						o.NetConn().Close()
					}
				}
			}()
			return conn, nil
		}
	}
	return nil, ErrNoAnswer
}

// learnNearby asks a host where it can be reached without a relay, for the next time.
func (c *Client) learnNearby(ctx context.Context, l *link) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var p api.NearbyPlaces
	if l.call(ctx, api.Nearby, nil, &p) != nil || p.Port < 1 || p.Port > 65535 {
		return
	}
	var list []string
	for _, text := range p.Addresses {
		if a, err := netip.ParseAddr(text); err == nil && access.AllowedAddr(a) && !a.IsLinkLocalUnicast() && len(list) < maxNear {
			list = append(list, netip.AddrPortFrom(a.Unmap().WithZone(""), uint16(p.Port)).String())
		}
	}
	device := c.device()
	c.mu.Lock()
	same := slices.Equal(c.host.Nearby, list) && (device == "" || c.host.Device == device)
	c.host.Nearby = list
	if device != "" {
		c.host.Device = device
	}
	next := c.host
	c.mu.Unlock()
	if !same && c.cfg.onWhere != nil {
		c.cfg.onWhere(next)
	}
}

// keepWhere saves where a computer can be reached.
func (c *Computers) keepWhere(h Host) {
	c.mu.Lock()
	hosts := c.hosts
	c.mu.Unlock()
	if hosts == nil {
		return
	}
	if err := hosts.where(h.ID, h.Device, h.Nearby); err != nil {
		log.Printf("cannot save where a computer is: %v", err)
	}
}
