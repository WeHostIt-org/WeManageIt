package winagent

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"wemanageit/internal/version"
	"wemanageit/internal/winps"
)

// Paths are where the installer keeps the agent.
type Paths struct{ Dir, Exe, State, Identity, Key, CA, Log string }

// DefaultPaths are below Program Files and ProgramData, as Windows has them
// and not as the environment says, which the caller could have changed.
func DefaultPaths() (Paths, error) {
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return Paths{}, err
	}
	data, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		return Paths{}, err
	}
	dir, state := filepath.Join(programs, Folder), filepath.Join(data, Folder)
	return Paths{Dir: dir, Exe: filepath.Join(dir, Exe), State: state, Identity: filepath.Join(state, "identity.json"),
		Key: filepath.Join(state, "enrollment.key"), CA: filepath.Join(state, "core-ca.pem"), Log: filepath.Join(state, "agent.log")}, nil
}

// systemRoot is the system drive, such as C:\.
func systemRoot() string {
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil || len(dir) < 3 {
		return `C:\`
	}
	return filepath.VolumeName(dir) + `\`
}

// wait is how long the agent gets to enrol; settle how long it must stay
// up after its options changed.
var wait, settle = 2 * time.Minute, 15 * time.Second

const usage = `Usage: wemanageit-agent.exe service install|options|status|uninstall [options]
Run it in an elevated PowerShell. See docs/AGENT-SETUP.md#windows.
`

// Main runs "service …" and returns the exit code.
func Main(args []string) (code int) {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		return 2
	}
	var err error
	say := func(format string, a ...any) { fmt.Printf("==> "+format+"\n", a...) }
	// Windows Installer shows nobody what the installer says, so it is kept.
	if slices.Contains(args, "--if-needed") {
		if f := setupLog(); f != nil {
			defer f.Close()
			say = func(format string, a ...any) { fmt.Fprintf(f, format+"\r\n", a...) }
			defer func() {
				if code != 0 {
					say("Not done: %v", err)
				}
			}()
		}
	}
	if args[0] != "status" && !windows.GetCurrentProcessToken().IsElevated() {
		err = errors.New("run this in an elevated PowerShell (Run as administrator)")
	} else {
		switch args[0] {
		case "install":
			err = install(args[1:], say)
		case "options":
			err = options(args[1:], say)
		case "uninstall":
			err = uninstall(say)
		case "status":
			err = status()
		default:
			fmt.Fprint(os.Stderr, usage)
			return 2
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "wemanageit-agent:", err)
		return 1
	}
	return 0
}

// open opens the agent's service; a nil service is one that is not there.
func open() (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, fmt.Errorf("the service manager cannot be reached: %w", err)
	}
	s, err := m.OpenService(ServiceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return m, nil, nil
	}
	if err != nil {
		m.Disconnect()
		return nil, nil, err
	}
	return m, s, nil
}

// IsService says whether the service manager started this process: the
// installer's service says so itself (ServiceFlag), others are recognised by
// their parent.
func IsService() bool {
	if slices.Contains(os.Args[1:], "-"+ServiceFlag) {
		return true
	}
	is, err := svc.IsWindowsService()
	return err == nil && is
}

// Stop stops the service and waits until its process has gone.
func Stop(s *mgr.Service) error {
	st, err := s.Control(svc.Stop)
	if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return nil
	}
	for end := time.Now().Add(time.Minute); err == nil && st.State != svc.Stopped; {
		if time.Now().After(end) {
			return errors.New("the service did not stop within a minute")
		}
		time.Sleep(300 * time.Millisecond)
		st, err = s.Query()
	}
	return err
}

// Restart restarts the agent's service (the upgrade helper uses it).
func Restart() error {
	m, s, err := open()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s == nil {
		return errors.New("the " + ServiceName + " service is not installed")
	}
	defer s.Close()
	if err := Stop(s); err != nil {
		return err
	}
	return s.Start()
}

func install(args []string, say func(string, ...any)) (err error) {
	o, err := Parse(args, os.Stderr)
	if err != nil {
		return err
	}
	if o.Key == "" {
		o.Key = strings.TrimSpace(os.Getenv(KeyVariable))
	}
	os.Unsetenv(KeyVariable)
	p, err := DefaultPaths()
	if err != nil {
		return err
	}
	m, s, err := open()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s != nil {
		defer s.Close()
	}
	_, statErr := os.Lstat(p.Identity)
	enrolled := statErr == nil
	if enrolled && o.Quiet {
		if s != nil {
			// The agent is set up: its identity and options stay, and it only
			// gets this program when that is a newer one.
			return refresh(p, s, say)
		}
		// Its data is from an agent that was removed: with a code the
		// computer enrols again.
		o.Force = o.Key != ""
	}
	if o.Core == "" || o.Key == "" {
		if o.Quiet {
			return errors.New("this computer has no agent yet, so the installer needs a code from Connect Environment")
		}
		return errors.New("--core and the onboarding key (" + KeyVariable + ") are required; use the command from Connect Environment in Core")
	}
	if enrolled && !o.Force {
		return fmt.Errorf("this computer is already enrolled (%s). Change its options with the command from Agent Options in Core; --force enrols it again as a new server", p.Identity)
	}
	if o.Quiet && s == nil {
		// Windows Installer takes back what it did when this fails; the rest
		// goes here.
		defer func() {
			if err != nil {
				_ = uninstall(func(string, ...any) {})
				_ = os.Remove(p.Key)
			}
		}()
	}
	if s != nil {
		say("Stopping the service")
		if err := Stop(s); err != nil {
			return err
		}
	}
	if err := PrivateFolder(p.State); err != nil {
		return err
	}
	if enrolled {
		if err := os.Rename(p.Identity, p.Identity+"."+time.Now().Format("20060102150405")+".bak"); err != nil {
			return err
		}
	}
	if err := copySelf(p); err != nil {
		return err
	}
	kept := []string{"-" + ServiceFlag, "-core", o.Core}
	if o.Name != "" {
		kept = append(kept, "-name", o.Name)
	}
	kept = append(kept, "-key-file", p.Key, "-identity", p.Identity)
	if o.CAFile != "" {
		ca, err := os.ReadFile(o.CAFile)
		if err != nil {
			return err
		}
		if err := os.WriteFile(p.CA, ca, 0o600); err != nil {
			return err
		}
		kept = append(kept, "-ca", p.CA)
	} else if o.Anchor != "" {
		kept = append(kept, "-ca-fingerprint", o.Anchor)
	}
	if err := os.WriteFile(p.Key, []byte(o.Key+"\n"), 0o600); err != nil {
		return err
	}
	if err := MakePrivate(p.Key); err != nil {
		return err
	}
	flags := o.Flags(kept, systemRoot())
	if s == nil {
		if s, err = m.CreateService(ServiceName, p.Exe, mgr.Config{StartType: mgr.StartAutomatic, DisplayName: DisplayName,
			Description: "Connects this computer to WeManageIt over HTTPS. It opens no port."}, flags...); err != nil {
			return fmt.Errorf("the service cannot be made: %w", err)
		}
		defer s.Close()
	} else if err := setFlags(s, p.Exe, flags); err != nil {
		return err
	}
	if err := recovery(s); err != nil {
		say("Windows will not restart the agent by itself after every failure: %v", err)
	}
	say("Starting the %s service", DisplayName)
	from := logSize(p.Log)
	if err := s.Start(); err != nil {
		return err
	}
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := os.Lstat(p.Identity); err == nil {
			os.Remove(p.Key)
			say("This computer is enrolled at %s. An administrator approves it there", o.Core)
			fmt.Printf("    Log: %s\n", p.Log)
			return nil
		}
		if strings.Contains(tail(p.Log, from), "(HTTP 401)") {
			return errors.New("Core did not accept the key: it was used already, has expired or was revoked. Get a new one from Connect Environment")
		}
	}
	return fmt.Errorf("the agent has not enrolled yet; it keeps trying. The end of its log (%s):\n%s", p.Log, tail(p.Log, from))
}

// recovery restarts the agent after it fails, also when it ends by itself
// with an error.
func recovery(s *mgr.Service) error {
	again := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 15 * time.Second}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{again, again, again}, 86400); err != nil {
		return err
	}
	return s.SetRecoveryActionsOnNonCrashFailures(true)
}

// commandLine is a service's program and arguments as Windows stores them.
func commandLine(exe string, flags []string) string {
	return windows.ComposeCommandLine(append([]string{exe}, flags...))
}

// serviceCommand is the program and the arguments the service runs with.
func serviceCommand(s *mgr.Service) ([]string, error) {
	// Aligned as the structure at its start needs.
	buf := make([]uint64, 1024)
	need := uint32(0)
	c := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&buf[0]))
	if err := windows.QueryServiceConfig(s.Handle, c, uint32(len(buf)*8), &need); err != nil {
		return nil, err
	}
	out, err := windows.DecomposeCommandLine(windows.UTF16PtrToString(c.BinaryPathName))
	if err != nil || len(out) == 0 {
		return nil, errors.New("the service's command line cannot be read")
	}
	return out, nil
}

// setFlags changes the service's command line and nothing else about it.
func setFlags(s *mgr.Service, exe string, flags []string) error {
	line, err := windows.UTF16PtrFromString(commandLine(exe, flags))
	if err != nil {
		return err
	}
	return windows.ChangeServiceConfig(s.Handle, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, windows.SERVICE_NO_CHANGE, line, nil, nil, nil, nil, nil, nil)
}

func options(args []string, say func(string, ...any)) error {
	o, err := Parse(args, os.Stderr)
	if err != nil {
		return err
	}
	m, s, err := open()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s == nil {
		return errors.New("the agent is not installed as a service here; use the command from Connect Environment in Core")
	}
	defer s.Close()
	before, err := serviceCommand(s)
	if err != nil {
		return err
	}
	after := o.Flags(before[1:], systemRoot())
	say("Agent options: %s", strings.Join(shown(before[1:]), " "))
	say("          now: %s", strings.Join(shown(after), " "))
	if err := setFlags(s, before[0], after); err != nil {
		return err
	}
	if err = restartAndWatch(s); err == nil {
		say("The agent restarted with its new options")
		return nil
	}
	// It does not run with them: the previous ones go back, so the computer
	// is not left offline.
	back := setFlags(s, before[0], before[1:])
	if back == nil {
		_ = Stop(s)
		back = s.Start()
	}
	if back != nil {
		return fmt.Errorf("the agent did not stay running (%w), and its previous options could not be put back: %v", err, back)
	}
	return fmt.Errorf("the agent did not stay running with the new options (%w), so the previous ones are back", err)
}

// shown leaves out what the installer always sets.
func shown(flags []string) []string {
	kept, _ := split(flags)
	return slices.DeleteFunc(slices.Clone(flags), func(f string) bool { return slices.Contains(kept, f) })
}

func restartAndWatch(s *mgr.Service) error {
	if err := Stop(s); err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		return err
	}
	for end := time.Now().Add(settle); time.Now().Before(end); time.Sleep(time.Second) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == svc.Stopped || st.State == svc.StopPending {
			return fmt.Errorf("it stopped, exit code %d", st.Win32ExitCode)
		}
	}
	return nil
}

// refresh gives an installed agent this program when it is newer, and sees
// to it that the agent runs.
func refresh(p Paths, s *mgr.Service, say func(string, ...any)) error {
	now := programVersion(p.Exe)
	if now != "" && !newer(version.Version, now) {
		say("The agent here is %s and this installer has %s: the agent stays as it is", now, version.Version)
		return start(s)
	}
	say("Updating the agent from %s to %s", cmp.Or(now, "an unknown version"), version.Version)
	if err := Stop(s); err != nil {
		return err
	}
	if err := copySelf(p); err != nil {
		_ = s.Start()
		return err
	}
	return s.Start()
}

// programVersion is what the program at exe says it is, or "".
func programVersion(exe string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "-version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// setupLog is where "service install --if-needed" says what it does.
func setupLog() *os.File {
	p, err := DefaultPaths()
	if err != nil || PrivateFolder(p.State) != nil {
		return nil
	}
	f, err := os.OpenFile(filepath.Join(p.State, "setup.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil
	}
	return f
}

func start(s *mgr.Service) error {
	err := s.Start()
	if errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return nil
	}
	return err
}

func uninstall(say func(string, ...any)) error {
	p, err := DefaultPaths()
	if err != nil {
		return err
	}
	m, s, err := open()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s != nil {
		defer s.Close()
		if err := Stop(s); err != nil {
			return fmt.Errorf("the service could not be stopped, so nothing was removed: %w", err)
		}
		if err := s.Delete(); err != nil {
			return err
		}
	}
	// Windows decides again when its updates install, as before the agent.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	if err := winps.Run(ctx, "updatepolicy", map[string]string{"decides": "windows"}, nil); err != nil {
		say("Who decides when Windows updates could not be given back to Windows: %v", err)
	}
	cancel()
	self, _ := os.Executable()
	for _, f := range []string{p.Exe, p.Exe + ".previous"} {
		// A program cannot delete itself on Windows; the MSI removes its own.
		if !strings.EqualFold(self, f) {
			_ = os.Remove(f)
		}
	}
	_ = os.Remove(p.Dir)
	say("The agent is removed. Its identity and data are still in %s", p.State)
	fmt.Println("    Revoke the server in Core too: Servers")
	return nil
}

func status() error {
	m, s, err := open()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	if s == nil {
		return errors.New("the agent is not installed as a service")
	}
	defer s.Close()
	st, err := s.Query()
	if err != nil {
		return err
	}
	name := map[svc.State]string{svc.Stopped: "stopped", svc.StartPending: "starting", svc.StopPending: "stopping", svc.Running: "running"}[st.State]
	fmt.Printf("The %s service is %s.\n", DisplayName, name)
	return nil
}

// copySelf puts the running program in the agent's folder.
func copySelf(p Paths) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.EqualFold(self, p.Exe) {
		return nil
	}
	// Only administrators write in Program Files, so the folder needs no
	// access list of its own.
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return err
	}
	return Replace(self, p.Exe)
}

// Replace puts a copy of src at dst, also while dst runs: Windows does not
// let a running program be overwritten, but it can be renamed. The renamed
// one (dst.old) goes the next time (Sweep).
func Replace(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if serr := out.Sync(); err == nil {
		err = serr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	old := fmt.Sprintf("%s.%d.old", dst, time.Now().UnixNano())
	moved := false
	if _, err = os.Lstat(dst); err == nil {
		if err = os.Rename(dst, old); err != nil {
			os.Remove(tmp)
			return err
		}
		moved = true
	}
	if err = os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		if moved {
			if back := os.Rename(old, dst); back != nil {
				return fmt.Errorf("%w, and the previous program is still at %s: %v", err, old, back)
			}
		}
		return err
	}
	if moved {
		_ = os.Remove(old) // Fails while it runs; Sweep removes it later.
	}
	return nil
}

// Sweep removes programs Replace left because they were running.
func Sweep(exe string) {
	left, _ := filepath.Glob(exe + ".*.old")
	for _, f := range left {
		_ = os.Remove(f)
	}
}

func logSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

// tail is the last lines written to the log after from.
func tail(path string, from int64) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "(no log yet)"
	}
	if from <= int64(len(raw)) {
		raw = raw[from:]
	}
	lines := bytes.Split(bytes.TrimSpace(raw), []byte("\n"))
	if len(lines) > 15 {
		lines = lines[len(lines)-15:]
	}
	return string(bytes.Join(lines, []byte("\n")))
}
