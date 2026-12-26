package client

// The folders and files of a project of another computer, for the files panel. They are only for the
// app window: agents get neither these methods nor the operations behind them.
//
// The other computer decides what is read. What it answers is not trusted: names that could not be in
// a folder are left out, texts of errors are cleaned, and nothing gets larger than it can be.
//
// Nothing is asked again by itself. What waits for its turn when the connection is lost is not sent
// over the next one.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/files"
)

const (
	// maxName is longer than a name can be, and maxLink than a path that can be opened.
	maxName, maxLink = 1024, 4096
	// maxText is the most that a host can send of a file: each byte that is not UTF-8 becomes three.
	maxText = 2*files.MaxSize + utf8.UTFMax
	// maxListing is more than the JSON of files.MaxEntries names takes.
	maxListing = 16 << 20
)

var errBadFiles = errors.New("The other computer sent an answer that cannot be used.")

// ListFiles returns the content of one folder of a project, like files.List. path is separated by "/",
// whatever the system of the other computer is, and is empty for the folder of the project.
func (c *Client) ListFiles(ctx context.Context, projectID, path string) (files.Listing, error) {
	l, done, err := c.reading(ctx)
	if err != nil {
		return files.Listing{}, err
	}
	defer done()
	var first api.FilePart
	if err := askFiles(ctx, l, api.FilesList, api.FilesArgs{ProjectID: c.own(projectID), Path: path}, &first); err != nil {
		return files.Listing{}, err
	}
	data, err := allPieces(ctx, l, first, maxListing)
	if err != nil {
		return files.Listing{}, err
	}
	var list files.Listing
	if json.Unmarshal(data, &list) != nil {
		return files.Listing{}, errBadFiles
	}
	return cleanListing(list), nil
}

// ReadFile returns one file of a project, like files.Read. reveal may only be true after the user
// asked to see a file with a secret name: without it, the other computer does not send its text.
func (c *Client) ReadFile(ctx context.Context, projectID, path string, reveal bool) (files.File, error) {
	l, done, err := c.reading(ctx)
	if err != nil {
		return files.File{}, err
	}
	defer done()
	var start api.FileStart
	if err := askFiles(ctx, l, api.FilesRead, api.ReadFileArgs{ProjectID: c.own(projectID), Path: path, Reveal: reveal}, &start); err != nil {
		return files.File{}, err
	}
	file := start.File
	file.Text, file.Size = "", max(file.Size, 0)
	if len(file.LinkedTo) > maxLink || strings.ContainsRune(file.LinkedTo, 0) {
		file.LinkedTo = ""
	}
	if file.Binary || file.Secret && !reveal {
		return file, nil
	}
	data, err := allPieces(ctx, l, start.FilePart, maxText)
	if err != nil {
		return files.File{}, err
	}
	if bytes.IndexByte(data, 0) >= 0 {
		file.Binary, file.Truncated = true, false
		return file, nil
	}
	// The text stays as it is in the file, also characters that do not show: the viewer marks them.
	file.Text = strings.ToValidUTF8(string(data), "\uFFFD")
	return file, nil
}

// FilesExist tells for each path, as for ReadFile, whether it is a file of a project. Those after the
// first api.MaxFilesExist get no answer but false. It does not wait for a file that is being read.
func (c *Client) FilesExist(ctx context.Context, projectID string, paths []string) ([]bool, error) {
	l, err := c.filesLink()
	if err != nil {
		return nil, err
	}
	var got []bool
	asked := paths[:min(len(paths), api.MaxFilesExist)]
	if err := askFiles(ctx, l, api.FilesExist, api.FilesExistArgs{ProjectID: c.own(projectID), Paths: asked}, &got); err != nil {
		return nil, err
	}
	out := make([]bool, len(paths))
	copy(out[:len(asked)], got)
	return out, nil
}

// filesLink returns the connection, if the other computer knows the operations for files.
func (c *Client) filesLink() (*link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.link == nil:
		return nil, errOffline
	case !slices.Contains(c.link.features, api.FeatureFiles):
		return nil, fmt.Errorf("FoxTerm on %s is too old for this. Update it there.", c.host.Name)
	}
	return c.link, nil
}

// reading waits until no other list or file is on its way from the other computer, so that one piece at
// most is ahead of what the terminals show. done must be called.
func (c *Client) reading(ctx context.Context) (l *link, done func(), err error) {
	if l, err = c.filesLink(); err != nil {
		return nil, nil, err
	}
	select {
	case l.files <- struct{}{}:
		return l, func() { <-l.files }, nil
	case <-l.done:
		return nil, nil, errLost
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// askFiles is link.call with a time limit, and with errors that can be shown.
func askFiles(ctx context.Context, l *link, op string, args, result any) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	limited, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := l.call(limited, op, args, result)
	var e *api.Error
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &e):
		reason := strings.Join(strings.Fields(delegate.Clean(e.Message)), " ")
		if runes := []rune(reason); len(runes) > maxReason {
			reason = string(runes[:maxReason]) + "…"
		}
		return &api.Error{Code: e.Code, Message: reason}
	}
	return err
}

// allPieces asks for the pieces after the first one, and returns them all together.
func allPieces(ctx context.Context, l *link, part api.FilePart, limit int) ([]byte, error) {
	data := part.Data
	for part.Next != 0 {
		var next api.FilePart
		if err := askFiles(ctx, l, api.FilesMore, api.MoreArgs{Next: part.Next}, &next); err != nil {
			return nil, err
		}
		// A host that sends nothing and says that there is more would be asked forever.
		if len(next.Data) == 0 || len(data) > limit {
			return nil, errBadFiles
		}
		data, part = append(data, next.Data...), next
	}
	if len(data) > limit {
		return nil, errBadFiles
	}
	return data, nil
}

// cleanListing leaves out what cannot be the name of one file, or appears twice, which the window
// could not tell apart. Characters that do not show stay: the window marks them, and the name has to
// lead back to the file.
func cleanListing(list files.Listing) files.Listing {
	out := files.Listing{Entries: []files.Entry{}, Truncated: list.Truncated}
	seen := map[string]bool{}
	for _, e := range list.Entries {
		switch {
		case e.Name == "" || e.Name == "." || e.Name == ".." || len(e.Name) > maxName || strings.ContainsAny(e.Name, "/\x00"),
			seen[e.Name], len(out.Entries) == files.MaxEntries:
			out.Truncated = true
		default:
			seen[e.Name] = true
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}
