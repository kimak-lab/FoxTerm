package client

import (
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// systemSSH returns the ssh of Windows. Another one, such as the one of Git, uses other settings.
func systemSSH() (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return exec.LookPath(filepath.Join(system, "OpenSSH", "ssh.exe"))
}

// hideWindow keeps a console window from opening, because the app has none.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
