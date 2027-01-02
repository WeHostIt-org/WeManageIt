package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"wemanageit/internal/platform"
)

// shell is a program on a pseudo console (Windows 10 1809 and later), with
// everything it starts in one job, so that closing it leaves nothing.
type shell struct {
	console windows.Handle
	in, out *os.File
	process windows.Handle
	job     *platform.Job
	mu      sync.Mutex // guards console against a resize after its end
	done    chan struct{}
	code    int
	closer  sync.Once
}

// windowsShell is the program for a requested command: Windows PowerShell,
// unless it names PowerShell 7 or the command prompt. What Core sends for
// Linux shells means the usual one here.
func windowsShell(command []string) (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	name := ""
	if len(command) > 0 {
		name = strings.ToLower(command[0])
	}
	switch name {
	case "cmd":
		return filepath.Join(system, "cmd.exe"), nil
	case "pwsh":
		path, err := exec.LookPath("pwsh.exe")
		if err != nil {
			return "", errors.New("PowerShell 7 is not installed on this computer")
		}
		return path, nil
	}
	return filepath.Join(system, `WindowsPowerShell\v1.0\powershell.exe`), nil
}

// Shell starts a shell on a new pseudo console, as the agent's user.
func Shell(spec Spec) (Session, error) {
	program, err := windowsShell(spec.Command)
	if err != nil {
		return nil, err
	}
	line := windows.EscapeArg(program)
	if !strings.EqualFold(filepath.Base(program), "cmd.exe") {
		line += " -NoLogo"
	}
	dir := os.Getenv("SystemDrive") + `\`
	if dir == `\` {
		dir = `C:\`
	}
	return startConsole(line, dir, spec.Cols, spec.Rows)
}

func startConsole(line, dir string, cols, rows int) (_ *shell, err error) {
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err = windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, err
	}
	if err = windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		windows.CloseHandle(inRead)
		windows.CloseHandle(inWrite)
		return nil, err
	}
	s := &shell{in: os.NewFile(uintptr(inWrite), "console-in"), out: os.NewFile(uintptr(outRead), "console-out"), done: make(chan struct{}), code: -1}
	cols, rows = Size(cols, rows)
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(cols), Y: int16(rows)}, inRead, outWrite, 0, &s.console)
	// The console has its own handles of these ends.
	windows.CloseHandle(inRead)
	windows.CloseHandle(outWrite)
	if err != nil {
		s.in.Close()
		s.out.Close()
		return nil, errors.New("This version of Windows has no terminal for the agent: " + err.Error())
	}
	defer func() {
		if err != nil {
			s.out.Close()
			windows.ClosePseudoConsole(s.console)
			s.in.Close()
			if s.job != nil {
				s.job.Close()
			}
		}
	}()
	list, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer list.Delete()
	// The attribute's value is the console's handle itself, not a pointer.
	if err = list.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&s.console)), unsafe.Sizeof(s.console)); err != nil {
		return nil, err
	}
	start := windows.StartupInfoEx{ProcThreadAttributeList: list.List()}
	start.Cb = uint32(unsafe.Sizeof(start))
	// Without this, a service's own output would be used in the console's
	// place.
	start.Flags = windows.STARTF_USESTDHANDLES
	command, err := windows.UTF16PtrFromString(line)
	if err != nil {
		return nil, err
	}
	folder, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return nil, err
	}
	if s.job, err = platform.NewJob(); err != nil {
		return nil, err
	}
	var p windows.ProcessInformation
	// It starts once it is in the job.
	if err = windows.CreateProcess(nil, command, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_SUSPENDED, nil, folder, &start.StartupInfo, &p); err != nil {
		return nil, err
	}
	defer windows.CloseHandle(p.Thread)
	s.process = p.Process
	if err = s.job.Add(p.Process); err == nil {
		_, err = windows.ResumeThread(p.Thread)
	}
	if err != nil {
		_ = windows.TerminateProcess(p.Process, 1)
		windows.CloseHandle(p.Process)
		return nil, err
	}
	go s.wait()
	return s, nil
}

// wait ends the session with its shell: the console is closed, which ends
// the output once it was read.
func (s *shell) wait() {
	_, _ = windows.WaitForSingleObject(s.process, windows.INFINITE)
	var code uint32
	if windows.GetExitCodeProcess(s.process, &code) == nil {
		s.code = int(int32(code))
	}
	windows.CloseHandle(s.process)
	close(s.done)
	s.job.Close()
	s.mu.Lock()
	console := s.console
	s.console = 0
	s.mu.Unlock()
	windows.ClosePseudoConsole(console)
	s.in.Close()
}

func (s *shell) Read(p []byte) (int, error) {
	n, err := s.out.Read(p)
	if err != nil {
		return n, io.EOF
	}
	return n, nil
}

func (s *shell) Write(p []byte) (int, error) { return s.in.Write(p) }

func (s *shell) Resize(cols, rows int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.console == 0 {
		return nil
	}
	return windows.ResizePseudoConsole(s.console, windows.Coord{X: int16(cols), Y: int16(rows)})
}

// Close stops the shell and everything started from it.
func (s *shell) Close() error {
	s.closer.Do(func() {
		s.job.Close()
		go func() {
			// Older versions wait in ClosePseudoConsole until somebody has
			// read what is left.
			_, _ = io.Copy(io.Discard, s.out)
			s.out.Close()
		}()
	})
	return nil
}

func (s *shell) ExitCode() int {
	select {
	case <-s.done:
		return s.code
	case <-afterSeconds(5):
		return -1
	}
}
