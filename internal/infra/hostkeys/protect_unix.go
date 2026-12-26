//go:build !windows

package hostkeys

import "os"

// makePrivate creates a folder that only its owner can open. Files in it are made with mode 0600.
func makePrivate(folder string) error {
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	return os.Chmod(folder, 0o700)
}

// syncFolder makes a file that was renamed in the folder survive a loss of power.
func syncFolder(folder string) error {
	f, err := os.Open(folder)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// seal does nothing: the mode of the file protects the key, as for ssh.
func seal(key []byte) ([]byte, error) { return key, nil }

func unseal(key []byte) ([]byte, error) { return key, nil }
