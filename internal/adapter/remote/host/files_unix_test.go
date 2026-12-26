//go:build !windows

package host

import (
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/files"
)

// A pipe is not opened, so nothing waits for whoever writes to it.
func TestFilesRefusePipes(t *testing.T) {
	_, d, p, _ := filesHost(t)
	if err := syscall.Mkfifo(filepath.Join(p.Path, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	for op, args := range map[string]any{
		api.FilesRead: api.ReadFileArgs{ProjectID: p.ID, Path: "pipe", Reveal: true},
		api.FilesList: api.FilesArgs{ProjectID: p.ID, Path: "pipe"},
	} {
		want := files.ErrNotFile
		if op == api.FilesList {
			want = files.ErrNotFolder
		}
		if _, e := d.body(op, args); e == nil || e.Message != want.Error() {
			t.Errorf("%s: %+v", op, e)
		}
	}
	var there []bool
	d.must(api.FilesExist, api.FilesExistArgs{ProjectID: p.ID, Paths: []string{"pipe"}}, &there)
	if !slices.Equal(there, []bool{false}) {
		t.Error(there)
	}
}
