package host

// The files of a project, for the files panel of another computer. Everything is read by package
// files, which keeps it inside the folder of the project. The device says which project, and this
// computer decides where that is. Package access gives these operations to the owner only, and there
// is none for agents.
//
// An answer is sent in pieces that the device asks for one by one. So at most one piece is on its way,
// and what a terminal shows waits behind that much and not behind a whole file.
//
// Nothing of the files and no path is in the log, and no error says where something is on this computer.

import (
	"errors"
	"io/fs"
	"slices"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/files"
)

const (
	// filePiece is how many bytes of an answer about files one piece has at most. In base64, a piece is
	// as large as one frame of output, so typing waits no longer behind a file than behind what a
	// program writes.
	filePiece = maxOutput / 4 * 3
	// maxFileCalls limits the operations on files of a device that run at the same time, because listing
	// a folder can take long and much of the processor.
	maxFileCalls = 4
	// maxFileRests limits the answers of a device that have pieces left. The oldest one is dropped, so
	// that a device that stops asking does not keep others from being answered.
	maxFileRests = 4
)

// deviceFiles is what the reading of files takes for one device, over all of its connections.
type deviceFiles struct {
	running chan struct{}
	// Under Server.mu:
	rests []fileRest // the oldest first
	last  uint64
}

// fileRest is what a connection has not been sent of an answer yet.
type fileRest struct {
	conn   *conn
	number uint64
	data   []byte
}

var (
	errFilesBusy  = &api.Error{Code: api.Busy, Message: "Too many files are being read on the other computer. Try again in a moment."}
	errFolderGone = &api.Error{Code: api.NotFound, Message: "The folder of the project is not there on the other computer."}
	errNoSuchFile = &api.Error{Code: api.NotFound, Message: "There is no such file or folder on the other computer."}
	errFileDenied = &api.Error{Code: api.Failed, Message: "FoxTerm on the other computer may not read this."}
	errFileFailed = &api.Error{Code: api.Failed, Message: "The other computer cannot read this."}
	errNoFileRest = &api.Error{Code: api.Failed, Message: "The rest of this is not there anymore. Try again."}
)

// fileError returns an error of package files for the device. Only errors with a fixed text are passed
// on: what the system says can name the folder, or tell about something outside of it.
func fileError(err error) error {
	for _, known := range []error{files.ErrPath, files.ErrNotFile, files.ErrNotFolder, files.ErrHidden} {
		if errors.Is(err, known) {
			return &api.Error{Code: api.Failed, Message: known.Error()}
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errNoSuchFile
	case errors.Is(err, fs.ErrPermission):
		return errFileDenied
	}
	return errFileFailed
}

func (s *Server) deviceFiles(device string) *deviceFiles {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.files[device]
	if d == nil {
		d = &deviceFiles{running: make(chan struct{}, maxFileCalls)}
		s.files[device] = d
	}
	return d
}

// dropFileRestsLocked forgets what was left to send to a connection that has ended.
func (s *Server) dropFileRestsLocked(c *conn) {
	if d := s.files[c.device]; d != nil {
		d.rests = slices.DeleteFunc(d.rests, func(r fileRest) bool { return r.conn == c })
	}
}

// startFiles runs an operation on files beside the others, unless too many of the device run already.
// It never waits, because what is typed is read by the same goroutine.
func (c *conn) startFiles(id uint64, run func()) {
	running := c.server.deviceFiles(c.device).running
	select {
	case running <- struct{}{}:
		c.server.work.Go(func() {
			defer func() { <-running }()
			run()
		})
	default:
		c.answer(id, nil, errFilesBusy)
	}
}

// firstPiece returns the start of data, and keeps the rest until the device asks for it.
func (c *conn) firstPiece(data []byte) api.FilePart {
	if len(data) <= filePiece {
		return api.FilePart{Data: data}
	}
	d := c.server.deviceFiles(c.device)
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	d.last++
	// Not for a connection that has ended: nothing would drop it anymore.
	if c.ctx.Err() == nil {
		if len(d.rests) == maxFileRests {
			d.rests = slices.Delete(d.rests, 0, 1)
		}
		d.rests = append(d.rests, fileRest{c, d.last, data[filePiece:]})
	}
	return api.FilePart{Data: data[:filePiece], Next: d.last}
}

func (c *conn) filesMore(a api.MoreArgs) (any, error) {
	d := c.server.deviceFiles(c.device)
	c.server.mu.Lock()
	defer c.server.mu.Unlock()
	i := slices.IndexFunc(d.rests, func(r fileRest) bool { return r.conn == c && r.number == a.Next })
	if i < 0 {
		return nil, errNoFileRest
	}
	data := d.rests[i].data
	if len(data) <= filePiece {
		d.rests = slices.Delete(d.rests, i, i+1)
		return api.FilePart{Data: data}, nil
	}
	d.rests[i].data = data[filePiece:]
	return api.FilePart{Data: data[:filePiece], Next: a.Next}, nil
}

// projectFolder returns the folder of a project of this computer, and writes to the log, once for each
// connection, that the device looks at its files.
func (c *conn) projectFolder(projectID string) (string, error) {
	name, ok := c.projectName(projectID)
	if !ok {
		return "", errNoSuchProject
	}
	dir, err := c.server.cfg.Manager.ProjectFolder(projectID)
	if err != nil {
		return "", errFolderGone // the error has the path of the folder
	}
	c.mu.Lock()
	logged := c.browsed[projectID]
	c.browsed[projectID] = true
	c.mu.Unlock()
	if !logged {
		e := c.event("files", "ok")
		e.Project = name
		c.server.cfg.Access.Log.Add(e)
	}
	return dir, nil
}

func (c *conn) filesList(a api.FilesArgs) (any, error) {
	dir, err := c.projectFolder(a.ProjectID)
	if err != nil {
		return nil, err
	}
	list, err := c.server.cfg.Files.List(dir, a.Path)
	if err != nil {
		return nil, fileError(err)
	}
	return c.firstPiece(marshal(list)), nil
}

func (c *conn) filesRead(a api.ReadFileArgs) (any, error) {
	dir, err := c.projectFolder(a.ProjectID)
	if err != nil {
		return nil, err
	}
	// Without Reveal, the text of a file with a secret name is not even read.
	file, err := c.server.cfg.Files.Read(dir, a.Path, a.Reveal)
	if err != nil {
		return nil, fileError(err)
	}
	// As bytes, because as a string in JSON, a text can grow to six times its size.
	text := []byte(file.Text)
	file.Text = ""
	return api.FileStart{File: file, FilePart: c.firstPiece(text)}, nil
}

func (c *conn) filesExist(a api.FilesExistArgs) (any, error) {
	dir, err := c.projectFolder(a.ProjectID)
	if err != nil {
		return nil, err
	}
	out := make([]bool, min(len(a.Paths), api.MaxFilesExist))
	for i := range out {
		out[i] = c.server.cfg.Files.IsFile(dir, a.Paths[i])
	}
	return out, nil
}
