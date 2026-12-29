package signer

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxKeyFile = 64 << 10

// BackupKeys writes the files with the keys, which stay encrypted: they are of no use without the secret, which is not in
// the backup.
func BackupKeys(dir, secret string, w io.Writer) error {
	if _, err := OpenKeys(dir, secret); err != nil { // a backup that nobody can open would only show later
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return err
	}
	z := gzip.NewWriter(w)
	t := tar.NewWriter(z)
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := t.WriteHeader(&tar.Header{Name: filepath.Base(f), Mode: 0o600, Size: int64(len(body))}); err != nil {
			return err
		}
		if _, err := t.Write(body); err != nil {
			return err
		}
	}
	if err := t.Close(); err != nil {
		return err
	}
	return z.Close()
}

// RestoreKeys checks all keys before it writes the first one, and never replaces another key.
func RestoreKeys(dir, secret string, r io.Reader) (int, error) {
	z, err := gzip.NewReader(r)
	if err != nil {
		return 0, fmt.Errorf("this is not a backup of keys: %w", err)
	}
	k, err := OpenKeys(dir, secret)
	if err != nil {
		return 0, err
	}
	found := map[string][]byte{}
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return 0, fmt.Errorf("the backup is damaged: %w", err)
		}
		org, ok := strings.CutSuffix(h.Name, ".json")
		if !ok || !ids.MatchString(org) || h.Size > maxKeyFile {
			return 0, fmt.Errorf("the backup has something else in it than keys: %q", h.Name)
		}
		body, err := io.ReadAll(t)
		if err != nil {
			return 0, fmt.Errorf("the backup is damaged: %w", err)
		}
		next, err := k.decode(org, body)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", h.Name, err)
		}
		if there, err := k.open(org); err == nil && !there.key.Equal(next.key) {
			return 0, fmt.Errorf("%s has another key already", org)
		}
		found[org] = body
	}
	if _, err := io.Copy(io.Discard, z); err != nil {
		return 0, fmt.Errorf("the backup is damaged: %w", err)
	}
	for org, body := range found {
		if err := write(k.path(org), body); err != nil {
			return 0, err
		}
	}
	return len(found), nil
}
