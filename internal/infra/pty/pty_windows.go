package pty

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PTY is the app's side of a terminal, and the program in it.
type PTY struct {
	in, out *os.File
	pid     int
	process windows.Handle
	// job has the program and everything it starts.
	job windows.Handle

	// mu keeps the console open while it is resized. console is 0 once it is closed.
	mu      sync.Mutex
	console windows.Handle

	hungUp, ended atomic.Bool
}

// Programs inherit whether they ignore Ctrl+C. The app ignores it if whatever started the app did
// so in a new process group, as the updater does.
var acceptCtrlC = sync.OnceFunc(func() {
	const ignore = 0
	_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(0, ignore)
})

// Start runs cmd in a new terminal. Only the path, arguments, folder, and environment of cmd are
// used, because os/exec cannot attach a program to a pseudo console.
func Start(cmd *exec.Cmd, cols, rows int) (_ *PTY, err error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	acceptCtrlC()

	p := &PTY{}
	defer func() {
		if err != nil {
			_ = p.Close()
		}
	}()
	var childIn, childOut windows.Handle
	if childIn, p.in, err = pipe(true); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(childIn)
	if childOut, p.out, err = pipe(false); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(childOut)
	if err := windows.CreatePseudoConsole(coord(cols, rows), childIn, childOut, 0, &p.console); err != nil {
		return nil, fmt.Errorf("cannot create a pseudo console: %w", err)
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The value is the handle itself, not a pointer to it.
	console := *(*unsafe.Pointer)(unsafe.Pointer(&p.console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, console, unsafe.Sizeof(p.console)); err != nil {
		return nil, err
	}
	startup := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	// With no handles, the program uses the console. Without the flag, it would write to the log file
	// of the app, if the output of the app goes there.
	startup.Flags = windows.STARTF_USESTDHANDLES

	path, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nil, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(cmd.Dir); err != nil {
			return nil, err
		}
	}
	env, err := environment(cmd.Environ())
	if err != nil {
		return nil, err
	}

	if p.job, err = windows.CreateJobObject(nil, nil); err != nil {
		return nil, err
	}
	// Apps that a shell opens may leave the job, and survive when the terminal is killed.
	if err := limitJob(p.job, windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK); err != nil {
		return nil, err
	}
	var info windows.ProcessInformation
	// Suspended, so that it cannot start another program before it is in the job.
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED
	if err := windows.CreateProcess(path, line, nil, nil, false, flags, &env[0], dir, &startup.StartupInfo, &info); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(info.Thread)
	p.process, p.pid = info.Process, int(info.ProcessId)
	err = windows.AssignProcessToJobObject(p.job, p.process)
	if err == nil {
		_, err = windows.ResumeThread(info.Thread)
	}
	if err != nil {
		_ = windows.TerminateProcess(p.process, 1)
		return nil, err
	}
	return p, nil
}

// pipe returns the program's end and the app's end. toChild is the direction.
func pipe(toChild bool) (windows.Handle, *os.File, error) {
	var r, w windows.Handle
	if err := windows.CreatePipe(&r, &w, nil, 0); err != nil {
		return 0, nil, err
	}
	if toChild {
		return r, os.NewFile(uintptr(w), "terminal input"), nil
	}
	return w, os.NewFile(uintptr(r), "terminal output"), nil
}

func coord(cols, rows int) windows.Coord { return windows.Coord{X: int16(cols), Y: int16(rows)} }

// environment is the format that CreateProcess takes: each variable ends with a zero, and so does
// the whole.
func environment(env []string) ([]uint16, error) {
	var block []uint16
	for _, kv := range env {
		if strings.ContainsRune(kv, 0) {
			return nil, syscall.EINVAL
		}
		block = append(append(block, utf16.Encode([]rune(kv))...), 0)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func limitJob(job windows.Handle, flags uint32) error {
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: flags},
	}
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	return err
}

func (p *PTY) Pid() int { return p.pid }

// AtPrompt looks for programs that the shell has started. Windows has no foreground program, so one that stays open in a window
// of its own counts too.
func (p *PTY) AtPrompt() bool {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(list)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(list, &entry); err == nil; err = windows.Process32Next(list, &entry) {
		if entry.ParentProcessID == uint32(p.pid) {
			return false
		}
	}
	return errors.Is(err, windows.ERROR_NO_MORE_FILES)
}

func (p *PTY) Write(data []byte) (int, error) { return p.in.Write(data) }

func (p *PTY) Read(buf []byte) (int, error) {
	n, err := p.out.Read(buf)
	if err != nil {
		p.ended.Store(true)
	}
	return n, err
}

func (p *PTY) Resize(cols, rows int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.console == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(p.console, coord(cols, rows))
}

func (p *PTY) Wait() error {
	if _, err := windows.WaitForSingleObject(p.process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(p.process, &code); err != nil {
		return err
	}
	// The output does not end by itself.
	go p.closeConsole()
	if code != 0 {
		return fmt.Errorf("exit status %d", code)
	}
	return nil
}

// Closing the console can take until the programs have exited and their output has been read.
func (p *PTY) Hangup() {
	p.hungUp.Store(true)
	go p.closeConsole()
}

func (p *PTY) Kill() { _ = windows.TerminateJobObject(p.job, 1) }

func (p *PTY) closeConsole() {
	p.mu.Lock()
	console := p.console
	p.console = 0
	p.mu.Unlock()
	if console != 0 {
		windows.ClosePseudoConsole(console)
	}
}

// Close must be called after Wait has returned.
func (p *PTY) Close() error {
	// A program that was just starting during Hangup can miss it, and then keeps the output open.
	if p.hungUp.Load() && !p.ended.Load() {
		p.Kill()
	}
	go p.closeConsole()
	for _, f := range []*os.File{p.in, p.out} {
		if f != nil {
			_ = f.Close()
		}
	}
	for _, h := range []*windows.Handle{&p.process, &p.job} {
		if *h != 0 {
			_ = windows.CloseHandle(*h)
			*h = 0
		}
	}
	return nil
}

// StartTree starts cmd without a terminal. kill stops it and its children, and must be called
// before cmd.Wait. The same happens when the context of cmd is done.
func StartTree(cmd *exec.Cmd) (kill func(), err error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	if err := limitJob(job, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}
	stop := sync.OnceFunc(func() {
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
	})
	// mu keeps the job open until the program is in it.
	var mu sync.Mutex
	mu.Lock()
	defer mu.Unlock()
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.Cancel = func() error {
		mu.Lock()
		defer mu.Unlock()
		stop()
		return cmd.Process.Kill()
	}
	if err := cmd.Start(); err != nil {
		stop()
		return nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		// If this fails, for example because the program has already exited, only that program is
		// stopped, not its children.
		_ = windows.AssignProcessToJobObject(job, process)
		_ = windows.CloseHandle(process)
	}
	return func() { _ = cmd.Cancel() }, nil
}
