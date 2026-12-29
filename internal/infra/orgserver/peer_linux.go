package orgserver

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// owner returns the process with the end of a connection at from, or 0.
func owner(from, to netip.AddrPort) int {
	f, err := os.Open("/proc/net/tcp")
	if err != nil {
		return 0
	}
	defer f.Close()
	a, b := hex(from), hex(to)
	socket := ""
	for lines := bufio.NewScanner(f); lines.Scan(); {
		// sl local remote st queues timer retransmits uid timeout inode
		if w := strings.Fields(lines.Text()); len(w) > 9 && w[1] == a && w[2] == b {
			socket = "socket:[" + w[9] + "]"
			break
		}
	}
	if socket == "" {
		return 0
	}
	files, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, file := range files {
		if to, err := os.Readlink(file); err == nil && to == socket {
			pid, _ := strconv.Atoi(strings.Split(file, "/")[2])
			return pid
		}
	}
	return 0
}

func hex(a netip.AddrPort) string {
	ip := a.Addr().Unmap().As4()
	return fmt.Sprintf("%08X:%04X", binary.NativeEndian.Uint32(ip[:]), a.Port())
}
