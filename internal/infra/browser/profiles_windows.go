package browser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// makePrivate creates a folder that only its owner and the system can open. Files in it inherit that,
// because the mode of a file means nothing on Windows.
func makePrivate(folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	// P: nothing is inherited from the folder above. OICI: files and folders in it inherit this.
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", user.User.Sid))
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	// The folder of each profile is protected too, so that doing this again for a folder above does not
	// rewrite every file of the profiles, or take away what the browser has added for its sandbox.
	return windows.SetNamedSecurityInfo(folder, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// inUse reports whether the browser of the profile in root runs. Chromium keeps the file "lockfile"
// open while it does, and Windows deletes the file when it ends. Whatever cannot be told counts as in
// use.
func inUse(root *os.Root, id string) bool {
	name, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), id, "lockfile"))
	if err != nil {
		return true
	}
	// Without sharing, this fails while anyone else has the file open.
	file, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err == nil {
		_ = windows.CloseHandle(file)
		return false
	}
	return !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) && !errors.Is(err, windows.ERROR_PATH_NOT_FOUND)
}
