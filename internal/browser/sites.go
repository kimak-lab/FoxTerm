package browser

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// The sites that the user does not let agents open. Agents can open every website except these. There
// is one list, for every profile that is for agents, and only the app window may change it. It is kept
// with the grants, in the same file with the same code (see grants.go): removing it takes the grants
// with it, and a list that is damaged, or that something else has written, gives no agent a browser
// until the user starts a new one.
//
// A site is a name or an IP address, never a path. A name holds with all of its subdomains, and every
// site on every port and protocol. It holds for what is written in an address: another name or address
// of the same server is not covered. localhost, or any loopback address, stands for this computer: its
// loopback names and addresses, its own name, and the network addresses that it has when the browser
// starts.
//
// The browser itself refuses the sites, for everything that it loads, also without the agent:
//   - A script that chooses the proxy (PAC) sends requests for a listed site to the bridge, which
//     refuses them, and all others straight to their site. So a browser with a list does not use a
//     proxy of the computer.
//   - A browser never asks such a script about localhost and link-local addresses, so those are refused
//     by rules for resolving names.
//   - WebRTC is kept from using UDP, which would go past the proxy.
//
// The filter of the bridge refuses the sites too, for what the agent asks and reads (see filter.go).

const (
	// The list has to fit on the command line of the browser.
	maxSites      = 500
	maxSitesBytes = 12 << 10
	// checkDomain is on every list: asking for a name in it shows whether the browser uses the list.
	// .invalid is never a real domain.
	checkDomain = "foxterm-check.invalid"
	// refuseName is what the bridge is called for a browser with rules for resolving names, which could
	// keep it from reaching 127.0.0.1.
	refuseName = "foxterm-refuse.invalid"
)

var (
	errSiteEntry = errors.New("Enter a site, such as example.com or 192.168.1.1.")
	errSitesFull = errors.New("The list of sites is full. Remove one first.")
)

// hostMapping turns a name into the one that a browser asks for, as UTS #46 says.
var hostMapping = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false), idna.BidiRule())

// canonicalHost returns a host as a browser compares it: a name in ASCII, lower case and without a dot
// at its end, or an IP address. The host of an address can be written in many ways, such as
// %41.example, example.com. or 0x7f.1.
func canonicalHost(host string) (name string, address netip.Addr, err error) {
	bracketed := strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]")
	if bracketed {
		host = host[1 : len(host)-1]
	}
	if host, err = url.PathUnescape(host); err != nil {
		return "", netip.Addr{}, errSiteEntry
	}
	if bracketed || strings.Contains(host, ":") {
		address, err = netip.ParseAddr(host)
		if err != nil || !address.Is6() || address.Zone() != "" {
			return "", netip.Addr{}, errSiteEntry
		}
		// ::ffff:127.0.0.1 is 127.0.0.1.
		return "", address.Unmap(), nil
	}
	if name, err = hostMapping.ToASCII(host); err != nil {
		return "", netip.Addr{}, errSiteEntry
	}
	name = strings.TrimRight(strings.ToLower(name), ".")
	if name == "" || strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r >= 0x7f || strings.ContainsRune(`"#%/:<>?@[\]^|`, r) }) {
		return "", netip.Addr{}, errSiteEntry
	}
	labels := strings.Split(name, ".")
	last := labels[len(labels)-1]
	// All digits make it a number too, also ones that are not valid, such as 08.
	if _, number := ipv4Number(last); !number && (last == "" || strings.Trim(last, "0123456789") != "") {
		return name, netip.Addr{}, nil
	}
	// A browser reads a host that ends in a number as an IPv4 address, in any of its forms.
	if len(labels) > 4 {
		return "", netip.Addr{}, errSiteEntry
	}
	var sum uint64
	for i, label := range labels {
		n, ok := ipv4Number(label)
		last := i == len(labels)-1
		if !ok || !last && n > 255 || last && n >= 1<<(8*(5-len(labels))) {
			return "", netip.Addr{}, errSiteEntry
		}
		if last {
			sum += n
		} else {
			sum += n << (8 * (3 - i))
		}
	}
	return "", netip.AddrFrom4([4]byte{byte(sum >> 24), byte(sum >> 16), byte(sum >> 8), byte(sum)}), nil
}

// ipv4Number reads a part of an IPv4 address: decimal, octal with a 0 before it, or hexadecimal with
// 0x. A number that is too large is still one, so that it is not taken for a name.
func ipv4Number(label string) (uint64, bool) {
	base := 10
	switch {
	case strings.HasPrefix(label, "0x"):
		base, label = 16, label[2:]
		if label == "" {
			return 0, true
		}
	case len(label) > 1 && label[0] == '0':
		base, label = 8, label[1:]
	}
	n, err := strconv.ParseUint(label, base, 64)
	if errors.Is(err, strconv.ErrRange) {
		return 1 << 40, true
	}
	return n, err == nil
}

// ParseSite reads what the user enters as a site, which can be a name, an address, or the address of a
// page, and returns it as the list keeps it. Only the site is kept, because no less than a whole site
// can be refused.
func ParseSite(input string) (string, error) {
	host := strings.TrimSpace(input)
	if _, after, found := strings.Cut(host, "://"); found {
		host = after
	}
	if i := strings.IndexAny(host, `/?#\`); i >= 0 {
		host = host[:i]
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	// Subdomains are always part of a site.
	host = strings.TrimPrefix(host, "*.")
	switch {
	case strings.HasPrefix(host, "["):
		end := strings.Index(host, "]")
		if end < 0 || end+1 < len(host) && !isPort(host[end+1:]) {
			return "", errSiteEntry
		}
		host = host[:end+1]
	case strings.Count(host, ":") == 1:
		i := strings.Index(host, ":")
		if !isPort(host[i:]) {
			return "", errSiteEntry
		}
		host = host[:i]
	}
	name, address, err := canonicalHost(host)
	if err != nil {
		return "", err
	}
	if address.IsValid() {
		return address.String(), nil
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", errSiteEntry
		}
	}
	if len(name) > 253 || name == checkDomain || strings.HasSuffix(name, "."+checkDomain) {
		return "", errSiteEntry
	}
	return name, nil
}

// isPort reports whether text is ":" and a port, or ":" alone.
func isPort(text string) bool {
	port, ok := strings.CutPrefix(text, ":")
	_, err := strconv.ParseUint(port, 10, 16)
	return ok && (port == "" || err == nil)
}

// banList is the list of refused sites as a browser is started with it.
type banList struct {
	// lost means that nobody knows what was on the list, so every site is refused.
	lost bool
	// names are refused with their subdomains, and addresses as they are.
	names     []string
	addresses []netip.Addr
	// local means that every loopback address is refused.
	local bool
	// unproxied are the patterns of hosts that a browser never asks a proxy about, so that rules for
	// resolving names have to refuse them.
	unproxied []string
}

// loopbackNames are names that lead to this computer on one system or another.
var loopbackNames = []string{"localhost", "loopback", "localhost.localdomain", "ip6-localhost", "ip6-loopback"}

// loopbackPatterns are the hosts of this computer that a browser never asks a proxy about. The ones
// with a dot at the end are how a name can be written too.
var loopbackPatterns = []string{
	"localhost", "localhost.", "*.localhost", "*.localhost.", "loopback", "loopback.",
	"127.*", "::1", "0.0.0.0", "::", "::ffff:7f*", "::ffff:0:0",
}

// newBanList makes the list of the sites as ParseSite has returned them. computer returns the names and
// addresses of this computer, which are refused with localhost.
func newBanList(sites []string, lost bool, computer func() (names []string, addresses []netip.Addr)) *banList {
	l := &banList{lost: lost, names: []string{checkDomain}}
	if lost {
		l.unproxied = []string{"*"}
		return l
	}
	for _, site := range sites {
		name, address, err := canonicalHost(site)
		switch {
		case err != nil:
			// What cannot be read cannot be left out either.
			return newBanList(nil, true, computer)
		case address.IsValid():
			if address.IsLoopback() || address.IsUnspecified() {
				l.local = true
			} else {
				l.addresses = append(l.addresses, address)
				if address.IsLinkLocalUnicast() {
					l.unproxied = append(l.unproxied, address.String())
					if address.Is4() {
						// The same address inside IPv6, as a browser writes it, leads there too.
						b := address.As4()
						l.unproxied = append(l.unproxied, fmt.Sprintf("::ffff:%x:%x", uint16(b[0])<<8|uint16(b[1]), uint16(b[2])<<8|uint16(b[3])))
					}
				}
			}
		case slices.Contains(loopbackNames, name):
			l.local = true
		default:
			l.names = append(l.names, name)
			if strings.HasSuffix(name, ".localhost") {
				l.unproxied = append(l.unproxied, name, name+".", "*."+name, "*."+name+".")
			}
		}
	}
	if l.local {
		l.unproxied = append(l.unproxied, loopbackPatterns...)
		names, addresses := computer()
		l.names = append(l.names, loopbackNames...)
		l.names = append(l.names, names...)
		l.addresses = append(l.addresses, addresses...)
	}
	slices.Sort(l.names)
	l.names = slices.Compact(l.names)
	slices.SortFunc(l.addresses, netip.Addr.Compare)
	l.addresses = slices.Compact(l.addresses)
	return l
}

// thisComputer returns the names of this computer, and its addresses in networks, as they are now.
func thisComputer() (names []string, addresses []netip.Addr) {
	if host, err := os.Hostname(); err == nil {
		if name, _, err := canonicalHost(host); err == nil && name != "" {
			short, _, _ := strings.Cut(name, ".")
			names = append(names, name, short, short+".local")
		}
	}
	all, _ := net.InterfaceAddrs()
	for _, a := range all {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		// An address that only holds in one link cannot be written in an address of a page.
		if address, ok := netip.AddrFromSlice(n.IP); ok && !address.Unmap().IsLoopback() && !address.Unmap().IsLinkLocalUnicast() {
			addresses = append(addresses, address.Unmap())
		}
	}
	return names, addresses
}

// Refuses reports whether agents may not open the address. One that cannot be read is refused.
func (l *banList) Refuses(u *url.URL) bool {
	if l.lost || u.Opaque != "" || u.Hostname() == "" {
		return true
	}
	name, address, err := canonicalHost(u.Hostname())
	switch {
	case err != nil:
		return true
	case address.IsValid():
		return l.local && (address.IsLoopback() || address.IsUnspecified()) || slices.Contains(l.addresses, address)
	}
	for {
		if _, found := slices.BinarySearch(l.names, name); found {
			return true
		}
		var more bool
		if _, name, more = strings.Cut(name, "."); !more {
			return false
		}
	}
}

// script is the proxy auto-config of the list. It does what Refuses does, with the hosts that a browser
// gives it, which are canonical except for a dot at the end and IPv4 addresses in IPv6.
func (l *banList) script(proxy string) string {
	// No name or address has a space or a quote in it.
	listed := " " + strings.Join(l.names, " ")
	for _, a := range l.addresses {
		listed += " " + a.String()
	}
	return `function FindProxyForURL(url, host) {
  var refused = "PROXY ` + proxy + `";
  if (` + strconv.FormatBool(l.lost) + `) return refused;
  var listed = "` + listed + ` ";
  var h = String(host).toLowerCase().replace(/^\[|\]$/g, "").replace(/\.+$/, "");
  var m = /^::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})$/.exec(h);
  if (m) {
    var a = parseInt(m[1], 16), b = parseInt(m[2], 16);
    h = [a >> 8, a & 255, b >> 8, b & 255].join(".");
  }
  if (` + strconv.FormatBool(l.local) + ` && (h === "::1" || h === "::" || h === "0.0.0.0" || /^127\.\d+\.\d+\.\d+$/.test(h))) return refused;
  for (var n = h; n;) {
    if (listed.indexOf(" " + n + " ") >= 0) return refused;
    var i = n.indexOf(".");
    n = i < 0 ? "" : n.substring(i + 1);
  }
  return "DIRECT";
}
`
}

// Arguments returns what a browser has to be started with so that it refuses these sites. proxy is a
// host and port where every request is refused.
func (l *banList) Arguments(proxy string) []string {
	var options []string
	if len(l.unproxied) > 0 {
		_, port, err := net.SplitHostPort(proxy)
		if err == nil {
			proxy = net.JoinHostPort(refuseName, port)
		}
		rules := "MAP " + refuseName + " 127.0.0.1"
		for _, pattern := range l.unproxied {
			rules += ", MAP " + pattern + " ~NOTFOUND"
		}
		options = append(options, "--host-resolver-rules="+rules)
	}
	return append(options,
		"--proxy-pac-url=data:application/x-ns-proxy-autoconfig;base64,"+base64.StdEncoding.EncodeToString([]byte(l.script(proxy))),
		"--webrtc-ip-handling-policy=disable_non_proxied_udp")
}

// forgetStored deletes what the websites of a profile have stored to answer requests themselves, without
// the network: their service workers, and what those keep. A listed site could still be shown from it.
// It is only called while the browser of the profile is not running. Logins stay.
func forgetStored(folder string) error {
	// No link leads it out of the profile.
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if err := root.RemoveAll(filepath.Join(entry.Name(), "Service Worker")); err != nil {
			return fmt.Errorf("cannot delete what websites have stored: %w", err)
		}
	}
	return nil
}

// Banned returns the sites that agents may not open. lost means that the list cannot be read, so agents
// get no browser until ResetBanned.
func (g *Grants) Banned() (sites []string, lost bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.banned), g.lost
}

// Sites returns the list for a browser that starts now, nil if agents can open every website.
func (g *Grants) Sites() Sites {
	sites, lost := g.Banned()
	if !lost && len(sites) == 0 {
		return nil
	}
	return newBanList(sites, lost, thisComputer)
}

// Ban adds a site to the list, and returns it as the list keeps it. Only the app window may call it. The
// caller then has to close the browsers of agents. A site that cannot be saved is refused until FoxTerm
// ends, and the site is returned with the error.
func (g *Grants) Ban(input string) (string, error) {
	site, err := ParseSite(input)
	if err != nil {
		return "", err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if slices.Contains(g.banned, site) {
		return site, nil
	}
	next := append(slices.Clone(g.banned), site)
	slices.Sort(next)
	if len(next) > maxSites || len(strings.Join(next, " ")) > maxSitesBytes {
		return "", errSitesFull
	}
	err = g.save(g.list, next, g.lost)
	g.banned = next
	if err != nil {
		// Without the key, the list from before is not used when FoxTerm starts again.
		_ = os.Remove(filepath.Join(g.profiles.folder, grantsKeyFile))
		return site, fmt.Errorf("Agents can no longer open %s, but this could not be saved. Check the list when FoxTerm has started again: %w", site, err)
	}
	return site, nil
}

// Unban takes a site off the list. Only the app window may call it.
func (g *Grants) Unban(site string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	i := slices.Index(g.banned, site)
	if i < 0 {
		return nil
	}
	next := slices.Delete(slices.Clone(g.banned), i, i+1)
	if err := g.save(g.list, next, g.lost); err != nil {
		return fmt.Errorf("Cannot save the list of sites: %w", err)
	}
	g.banned = next
	return nil
}

// ResetBanned starts an empty list in the place of one that is lost, which lets agents open every
// website again. Only the app window may call it, when the user asks.
func (g *Grants) ResetBanned() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.lost {
		return nil
	}
	if err := g.save(g.list, nil, false); err != nil {
		return fmt.Errorf("Cannot save the list of sites: %w", err)
	}
	g.banned, g.lost = nil, false
	return nil
}
