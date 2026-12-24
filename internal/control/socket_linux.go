package control

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// runUser has a private folder for each user who is logged in. Tests replace it.
var runUser = "/run/user"

// runtimeDir returns the folder that XDG_RUNTIME_DIR normally names, or "" if there is none. Some
// programs start MCP servers without that variable.
func runtimeDir() string {
	uid := os.Getuid()
	dir := filepath.Join(runUser, strconv.Itoa(uid))
	var st syscall.Stat_t
	if err := syscall.Lstat(dir, &st); err != nil {
		return ""
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != uid || st.Mode&0o077 != 0 {
		return ""
	}
	return dir
}
