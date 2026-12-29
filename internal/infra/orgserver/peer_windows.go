package orgserver

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// row is MIB_TCPROW_OWNER_PID. The addresses and ports are in the order of the network.
type row struct {
	state                                    uint32
	localIP, localPort, remoteIP, remotePort [4]byte
	pid                                      uint32
}

// owner returns the process with the end of a connection at from, or 0.
func owner(from, to netip.AddrPort) int {
	const all = 5 // TCP_TABLE_OWNER_PID_ALL
	size := uint32(64 << 10)
	for range 5 {
		buf := make([]uint32, size/4+1)
		r, _, _ := getTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, all, 0)
		if windows.Errno(r) == windows.ERROR_INSUFFICIENT_BUFFER {
			continue // size is what it needs now
		}
		if r != 0 {
			return 0
		}
		same := func(a netip.AddrPort, ip, port [4]byte) bool {
			return a.Addr().Unmap().As4() == ip && a.Port() == binary.BigEndian.Uint16(port[:2])
		}
		for _, t := range unsafe.Slice((*row)(unsafe.Pointer(&buf[1])), buf[0]) {
			if same(from, t.localIP, t.localPort) && same(to, t.remoteIP, t.remotePort) {
				return int(t.pid)
			}
		}
		return 0
	}
	return 0
}
