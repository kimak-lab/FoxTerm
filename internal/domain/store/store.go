// Package store has the port for what is kept in a file.
package store

// File is one file that is read and written as a whole.
type File interface {
	// Read returns an error that is fs.ErrNotExist if there is no file yet.
	Read() ([]byte, error)
	// Write replaces the contents, and never leaves them half-written.
	Write(body []byte) error
	// SetAside gives a file that makes no sense another name, so that it can still be repaired. It returns
	// where the file is then.
	SetAside() (string, error)
}
