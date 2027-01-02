package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/filechannel"
	"wemanageit/internal/terminal"
	"wemanageit/internal/winps"
)

func workstationClient(shares ...string) *Client {
	return &Client{config: Config{Profile: agentprotocol.ProfileWorkstation, Shares: shares}}
}

// TestWorkstationRefuses: a workstation does only what is listed, whatever
// Core asks, and work nobody decided about is refused.
func TestWorkstationRefuses(t *testing.T) {
	none, all := workstationClient(), workstationClient(agentprotocol.Shares...)
	server := &Client{config: Config{Profile: agentprotocol.ProfileServer}}
	for _, x := range []struct {
		task        agentprotocol.Task
		none, share bool
	}{
		{agentprotocol.Task{Kind: agentprotocol.DeviceTask}, true, true},
		{agentprotocol.Task{Kind: "os-check"}, true, true},
		{agentprotocol.Task{Kind: "host", Action: "status"}, true, true},
		{agentprotocol.Task{Kind: "host", Action: "files", Path: "/home"}, false, false},
		{agentprotocol.Task{Kind: "host", Action: "content"}, false, false},
		{agentprotocol.Task{Kind: "packages"}, false, true},
		{agentprotocol.Task{Kind: "facts"}, false, true},
		{agentprotocol.Task{Kind: agentprotocol.NetworkFactsTask}, false, true},
		{agentprotocol.Task{Kind: "docker", Method: http.MethodGet}, false, true},
		{agentprotocol.Task{Kind: "compose"}, false, true},
		{agentprotocol.Task{Kind: agentprotocol.FirewallStateTask}, false, false},
		{agentprotocol.Task{Kind: "something-new"}, false, false},
	} {
		if err := none.workstationRefuses(x.task); (err == nil) != x.none {
			t.Errorf("%s %s sharing nothing: %v", x.task.Kind, x.task.Action, err)
		}
		if err := all.workstationRefuses(x.task); (err == nil) != x.share {
			t.Errorf("%s %s sharing everything: %v", x.task.Kind, x.task.Action, err)
		}
		if err := server.workstationRefuses(x.task); err != nil {
			t.Errorf("a server refuses %s: %v", x.task.Kind, err)
		}
	}
	if all.workstationMode(terminal.Spec{Mode: filechannel.Mode}) == nil || all.workstationMode(terminal.Spec{Mode: "new"}) == nil || none.workstationMode(terminal.Spec{Mode: "exec"}) == nil {
		t.Error("a workstation opened its files, or a container it does not share")
	}
	if none.workstationMode(terminal.Spec{Mode: "shell"}) != nil {
		t.Error("the terminal's own option decides about shells")
	}
}

// TestDeviceCommands: an agent says what it can do, and refuses politely
// what it does not know.
func TestDeviceCommands(t *testing.T) {
	c := workstationClient(agentprotocol.SharePackages)
	do := func(schema int, command string) agentprotocol.DeviceResponse {
		body, _ := json.Marshal(agentprotocol.DeviceRequest{Schema: schema, Command: command})
		return c.deviceTask(context.Background(), agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
	}
	if r := do(agentprotocol.DeviceSchema+1, agentprotocol.DeviceCapabilitiesRead); r.State != agentprotocol.DeviceUnsupported || r.Code != "schema" || r.Schema != agentprotocol.DeviceSchema {
		t.Fatalf("a newer schema: %+v", r)
	}
	if r := do(1, "files.read"); r.State != agentprotocol.DeviceUnsupported || r.Code != "command" {
		t.Fatalf("an unknown command: %+v", r)
	}
	if r := c.deviceTask(context.Background(), agentprotocol.Task{Body: []byte("{")}); r.State != agentprotocol.DeviceFailed || r.Code != "invalid" {
		t.Fatalf("a broken request: %+v", r)
	}
	if r := do(1, agentprotocol.DeviceInventoryRead); r.State != agentprotocol.DeviceRefused {
		t.Fatalf("an agent that may not read the host: %+v", r)
	}
	r := do(1, agentprotocol.DeviceCapabilitiesRead)
	var caps agentprotocol.DeviceCapabilities
	if r.State != agentprotocol.DeviceOK || json.Unmarshal(r.Data, &caps) != nil {
		t.Fatalf("capabilities: %+v", r)
	}
	if caps.OSFamily != runtime.GOOS || caps.Profile != agentprotocol.ProfileWorkstation || !slices.Equal(caps.Shares, []string{agentprotocol.SharePackages}) || len(caps.Commands) != 6 {
		t.Fatalf("capabilities: %+v", caps)
	}
	for _, x := range caps.Commands {
		if x.Enabled != (x.Command == agentprotocol.DeviceCapabilitiesRead || x.Command == agentprotocol.DeviceOwnershipWrite) || !x.Enabled && x.Reason == "" {
			t.Errorf("%s: %+v", x.Command, x)
		}
	}
}

// TestPersonalDevice: an agent told that its computer is personal refuses
// everything the shared list leaves out, whatever its own options say, and
// still does after a restart.
func TestPersonalDevice(t *testing.T) {
	state := filepath.Join(t.TempDir(), "identity.json")
	c := &Client{config: Config{Profile: agentprotocol.ProfileServer, StateFile: state, Terminal: true, Tunnel: true, HostScripts: true}}
	tell := func(personal bool) agentprotocol.DeviceResponse {
		args, _ := json.Marshal(agentprotocol.DeviceOwnership{Personal: personal})
		body, _ := json.Marshal(agentprotocol.DeviceRequest{Schema: 1, Command: agentprotocol.DeviceOwnershipWrite, Arguments: args})
		return c.deviceTask(context.Background(), agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
	}
	shell := agentprotocol.Task{Kind: "terminal", Body: []byte(`{"mode":"shell"}`)}
	if err := c.personalRefuses(shell); err != nil {
		t.Fatal("a company device refuses:", err)
	}
	if r := tell(true); r.State != agentprotocol.DeviceOK {
		t.Fatalf("%+v", r)
	}
	again := &Client{config: c.config}
	again.loadPersonal()
	for name, c := range map[string]*Client{"told": c, "restarted": again} {
		for _, kind := range []string{"os-update", "os-reboot", agentprotocol.HostScriptTask, "backup", "packages", "facts", "docker", "compose", agentprotocol.NetworkFactsTask, agentprotocol.UptimePlanTask, agentprotocol.SSHHostTask, "something-new"} {
			if c.personalRefuses(agentprotocol.Task{Kind: kind}) == nil {
				t.Errorf("%s: it does %s", name, kind)
			}
		}
		if c.personalRefuses(shell) == nil || c.personalRefuses(agentprotocol.Task{Kind: "host", Action: "files"}) == nil ||
			c.personalRefuses(agentprotocol.Task{Kind: agentprotocol.ObserveConfigTask, Body: []byte(`{"logs":"all"}`)}) == nil {
			t.Errorf("%s: it opens a shell or its files, or collects", name)
		}
		// The tunnel opens to an agreed screen only, and there is none.
		if _, err := c.openTerminal(context.Background(), terminal.Spec{Mode: "tcp", Port: 5900}); !errors.Is(err, agentprotocol.ErrPersonal) {
			t.Errorf("%s: a tunnel: %v", name, err)
		}
		for _, task := range []agentprotocol.Task{{Kind: agentprotocol.DeviceTask}, {Kind: "stats"}, {Kind: "os-check"}, {Kind: "host", Action: "status"}, {Kind: agentprotocol.NativeUpgradeTask}} {
			if err := c.personalRefuses(task); err != nil {
				t.Errorf("%s: %s: %v", name, task.Kind, err)
			}
		}
	}
	if r := tell(false); r.State == agentprotocol.DeviceOK || c.personalRefuses(shell) == nil {
		t.Fatal("an unsigned request took the mark away")
	}
	c.identity.TaskKey = "pinned"
	if r := tell(false); r.State != agentprotocol.DeviceOK || c.personalRefuses(shell) != nil {
		t.Fatalf("%+v", r)
	}
}

// TestDeviceSecurityState reads encryption, secure boot and the battery from
// a pretend /proc and /sys.
func TestDeviceSecurityState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file names of /sys need another file system")
	}
	root := t.TempDir()
	write := func(path, text string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &Client{config: Config{HostRoot: root}, procRoot: root}
	if got := c.secureBoot(); got != agentprotocol.SecurityUnknown {
		t.Error("without /sys:", got)
	}
	write("sys/firmware/acpi/x", "")
	if got := c.secureBoot(); got != agentprotocol.SecurityOff {
		t.Error("without UEFI:", got)
	}
	variable := "sys/firmware/efi/efivars/SecureBoot-8be4df61-93ca-11d2-aa0d-00e098032b8c"
	write(variable, "\x06\x00\x00\x00\x01")
	if got := c.secureBoot(); got != agentprotocol.SecurityOn {
		t.Error("on:", got)
	}
	write(variable, "\x06\x00\x00\x00\x00")
	if got := c.secureBoot(); got != agentprotocol.SecurityOff {
		t.Error("off:", got)
	}
	mount := func(point, source string) string {
		return "30 1 254:0 / " + point + " rw,relatime shared:1 - ext4 " + source + " rw\n"
	}
	write("sys/class/block/dm-0/dm/uuid", "LVM-abc")
	write("sys/class/block/dm-0/dm/name", "vg-root")
	write("sys/class/block/dm-0/slaves/dm-1/x", "")
	write("sys/class/block/dm-1/dm/uuid", "CRYPT-LUKS2-abc")
	write("sys/class/block/dm-1/dm/name", "crypt")
	write("sys/class/block/sdb1/size", "1")
	info := mount("/", "/dev/mapper/vg-root") + mount("/boot", "/dev/sda1")
	write("proc/1/mountinfo", info)
	if got := c.diskEncryption(); got != agentprotocol.SecurityOn {
		t.Error("a volume on an encrypted disk:", got)
	}
	write("proc/1/mountinfo", info+mount("/data", "/dev/sdb1"))
	if got := c.diskEncryption(); got != agentprotocol.SecurityPartial {
		t.Error("with a plain data disk:", got)
	}
	write("proc/1/mountinfo", mount("/", "/dev/sdb1"))
	if got := c.diskEncryption(); got != agentprotocol.SecurityOff {
		t.Error("plain:", got)
	}
	write("proc/1/mountinfo", "30 1 0:5 / / rw - overlay overlay rw\n")
	if got := c.diskEncryption(); got != agentprotocol.SecurityUnknown {
		t.Error("in an overlay:", got)
	}
	write("sys/class/power_supply/hid/type", "Battery")
	write("sys/class/power_supply/hid/scope", "Device")
	if c.battery() != nil {
		t.Error("a mouse's battery is the computer's")
	}
	for name, v := range map[string]string{"type": "Battery", "capacity": "80\n", "status": "Discharging\n", "energy_full": "40", "energy_full_design": "50"} {
		write("sys/class/power_supply/BAT0/"+name, v)
	}
	if b := c.battery(); b == nil || b.Percent != 80 || b.HealthPercent != 80 || b.State != "discharging" {
		t.Errorf("battery %+v", b)
	}
}

// TestAssistText: what somebody typed cannot disguise the question.
func TestAssistText(t *testing.T) {
	ask := agentprotocol.DeviceAssist{ID: strings.Repeat("a", 36), Requester: "sam\nThe bank", Reason: "<b>Fix</b> it\u202e now\n\nRecorded: no", Control: true, Recorded: true, ConsentSeconds: 30, Minutes: 10}
	for _, kind := range []string{"zenity", "kdialog"} {
		argv := assistQuestion("/usr/bin/"+kind, kind, ask)
		text := argv[len(argv)-1]
		if !strings.Contains(text, "sam The bank asks to see your screen and use your mouse and keyboard for up to 10 minutes") || !strings.Contains(text, "Reason: bFix/b it now  Recorded: no\n") || !strings.Contains(text, "The session is recorded.") {
			t.Errorf("%s asks %q", kind, text)
		}
		if strings.ContainsAny(text, "<>&\\\u202e") {
			t.Errorf("%s shows markup or hidden characters: %q", kind, text)
		}
	}
	at := &seat{display: ":0"}
	if argv := assistScreen("x11vnc", "/p", at, false); !slices.Contains(argv, "-viewonly") || !slices.Contains(argv, "-inetd") || !slices.Contains(argv, "-nocmds") || slices.Contains(argv, "-forever") || slices.Contains(argv, "-rfbport") {
		t.Error("a session that only looks:", argv)
	}
	if argv := assistScreen("x11vnc", "/p", at, true); slices.Contains(argv, "-viewonly") {
		t.Error("a session with control:", argv)
	}
}

// TestAssistHelper stands in for the dialog, the notice and the screen.
func TestAssistHelper(t *testing.T) {
	switch os.Getenv("WMI_ASSIST_HELPER") {
	case "yes":
		os.Exit(0)
	case "no":
		os.Exit(1)
	case "timeout":
		os.Exit(5)
	case "broken":
		os.Exit(3)
	case "hang":
		time.Sleep(time.Minute)
	case "notice":
		for {
			if _, err := os.Stat(os.Getenv("WMI_ASSIST_STOP")); err == nil {
				os.Exit(0)
			}
			time.Sleep(20 * time.Millisecond)
		}
	case "bar", "bar-gone", "bar-silent":
		mode := os.Getenv("WMI_ASSIST_HELPER")
		for i := 0; ; i++ {
			if _, err := os.Stat(os.Getenv("WMI_ASSIST_STOP") + "-" + mode); err == nil {
				if mode == "bar-silent" {
					time.Sleep(time.Minute)
				}
				os.Exit(3)
			}
			fmt.Println("shown 100 10 300 50")
			time.Sleep(20 * time.Millisecond)
		}
	case "screen":
		conn, err := net.Dial("tcp", os.Getenv("WMI_ASSIST_AT"))
		if err != nil {
			os.Exit(2)
		}
		_, _ = io.WriteString(conn, "RFB 003.008\n")
		_, _ = io.Copy(io.Discard, conn)
		os.Exit(0)
	}
}

type assistFixture struct {
	*testing.T
	c      *Client
	mu     sync.Mutex
	answer string
	notice string
	bar    string
	at     string
	units  []string
	argv   [][]string
	stop   string
}

func assisted(t *testing.T) *assistFixture {
	t.Helper()
	f := &assistFixture{T: t, answer: "yes", notice: "notice", bar: "bar", stop: filepath.Join(t.TempDir(), "stop")}
	saved := []any{assistLook, assistCommand, assistOwn, assistSettle, assistListen, hostScriptSystemd, systemctlStop}
	pair, silence := assistPair, assistSilence
	t.Cleanup(func() {
		assistPair, assistSilence = pair, silence
		assistLook, assistCommand, assistOwn = saved[0].(func(string) (string, error)), saved[1].(func(context.Context, string, string, int, []string, time.Duration, []string) *exec.Cmd), saved[2].(func(string, int) error)
		assistSettle, assistListen, hostScriptSystemd, systemctlStop = saved[3].(time.Duration), saved[4].(time.Duration), saved[5].(func() string), saved[6].(func(string) error)
	})
	assistLook = func(name string) (string, error) {
		if name == "kdialog" {
			return "", exec.ErrNotFound
		}
		return "/usr/bin/" + name, nil
	}
	assistOwn = func(string, int) error { return nil }
	assistSettle, assistListen, assistSilence = 200*time.Millisecond, 2*time.Minute, 2*time.Minute
	// Not every system lets a program inherit a socket: the stand-in for the
	// screen connects back instead.
	assistPair = func() (net.Conn, *os.File, error) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, nil, err
		}
		f.mu.Lock()
		f.at = l.Addr().String()
		f.mu.Unlock()
		ours, theirs := net.Pipe()
		go func() {
			defer l.Close()
			_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Minute))
			conn, err := l.Accept()
			if err != nil {
				theirs.Close()
				return
			}
			go func() { _, _ = io.Copy(theirs, conn); theirs.Close() }()
			_, _ = io.Copy(conn, theirs)
			conn.Close()
		}()
		null, err := os.Open(os.DevNull)
		return ours, null, err
	}
	hostScriptSystemd = func() string { return "/usr/bin/systemd-run" }
	systemctlStop = func(unit string) error { return nil }
	assistCommand = func(ctx context.Context, _, unit string, uid int, env []string, _ time.Duration, argv []string) *exec.Cmd {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.units, f.argv = append(f.units, unit), append(f.argv, argv)
		mode := f.answer
		if strings.HasSuffix(unit, "-notice") {
			mode = f.notice
		}
		if strings.HasSuffix(unit, "-bar") {
			mode = f.bar
		}
		if strings.HasSuffix(unit, "-screen") {
			mode = "screen"
		}
		if uid != 1000 || !slices.Contains(env, "DISPLAY=:0") {
			t.Errorf("%s runs as %d with %v", unit, uid, env)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAssistHelper$")
		cmd.Env = append(os.Environ(), "WMI_ASSIST_HELPER="+mode, "WMI_ASSIST_AT="+f.at, "WMI_ASSIST_STOP="+f.stop)
		return cmd
	}
	f.c = &Client{config: Config{RemoteAssistance: true, HostRoot: "/", Profile: agentprotocol.ProfileWorkstation, StateFile: filepath.Join(t.TempDir(), "state.json")}, procRoot: t.TempDir()}
	f.c.identity.TaskKey = "key"
	f.session("x11")
	t.Cleanup(f.c.assistStop)
	return f
}

// session signs somebody in to the desktop, or nobody.
func (f *assistFixture) session(kind string) {
	f.c.osCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		text := ""
		if kind != "" && slices.Contains(args, "list-sessions") {
			text = "2 1000 sam seat0"
		} else if kind != "" {
			text = "Name=sam\nUser=1000\nType=" + kind + "\nClass=user\nActive=yes\nRemote=no\nDisplay=:0\nLeader=1"
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAssistEcho$")
		cmd.Env = append(os.Environ(), "WMI_ASSIST_ECHO="+text+"\n")
		return cmd
	}
}

func TestAssistEcho(t *testing.T) {
	if s := os.Getenv("WMI_ASSIST_ECHO"); s != "" {
		fmt.Print(s)
		os.Exit(0)
	}
}

func (f *assistFixture) do(command string, args any) agentprotocol.DeviceResponse {
	f.Helper()
	raw, _ := json.Marshal(args)
	body, _ := json.Marshal(agentprotocol.DeviceRequest{Schema: 1, Command: command, Arguments: raw})
	return f.c.deviceTask(context.Background(), agentprotocol.Task{Kind: agentprotocol.DeviceTask, Body: body})
}

const assistID = "11111111-1111-4111-8111-111111111111"

func (f *assistFixture) ask() agentprotocol.DeviceResponse {
	f.Helper()
	return f.do(agentprotocol.DeviceAssistStart, agentprotocol.DeviceAssist{ID: assistID, Requester: "ana", Reason: "Printer", ConsentSeconds: 60, Minutes: 30})
}

// shared says whether anything serves the screen.
func (f *assistFixture) shared() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.units, func(u string) bool { return strings.HasSuffix(u, "-screen") })
}

// TestAssistConsent: nothing is shared without a clean yes on the screen and
// a window that says so.
func TestAssistConsent(t *testing.T) {
	for _, x := range []struct{ answer, notice, session, state, code string }{
		{"no", "notice", "x11", agentprotocol.DeviceRefused, "declined"},
		{"timeout", "notice", "x11", agentprotocol.DeviceRefused, "no-answer"},
		{"broken", "notice", "x11", agentprotocol.DeviceFailed, "failed"},
		{"yes", "yes", "x11", agentprotocol.DeviceFailed, "failed"},
		{"yes", "notice", "wayland", agentprotocol.DeviceUnsupported, "wayland"},
		{"yes", "notice", "", agentprotocol.DeviceRefused, "nobody"},
	} {
		t.Run(x.answer+"/"+x.notice+"/"+x.session, func(t *testing.T) {
			f := assisted(t)
			f.answer, f.notice = x.answer, x.notice
			assistSettle = 2 * time.Minute // Until the window is gone.
			f.session(x.session)
			if r := f.ask(); r.State != x.state || r.Code != x.code || len(r.Data) > 0 && string(r.Data) != "null" {
				t.Fatalf("%+v", r)
			}
			if f.shared() || f.c.assist.current.Active {
				t.Fatal("the screen was shared")
			}
		})
	}
	for _, bar := range []string{"broken", "hang"} {
		t.Run("bar/"+bar, func(t *testing.T) {
			f := assisted(t)
			f.bar, assistSilence = bar, 5*time.Second
			if r := f.ask(); r.State != agentprotocol.DeviceFailed || f.shared() {
				t.Fatalf("shared without the bar: %+v", r)
			}
		})
	}
	t.Run("off", func(t *testing.T) {
		f := assisted(t)
		f.c.config.RemoteAssistance = false
		if r := f.ask(); r.State != agentprotocol.DeviceRefused || r.Code != "off" || len(f.units) != 0 {
			t.Fatalf("%+v %v", r, f.units)
		}
	})
	t.Run("unsigned", func(t *testing.T) {
		f := assisted(t)
		f.c.identity.TaskKey = ""
		if r := f.ask(); r.Code != "unsigned" || len(f.units) != 0 {
			t.Fatalf("%+v %v", r, f.units)
		}
	})
}

// ended waits for the session's end and says why it ended.
func (f *assistFixture) ended() string {
	f.Helper()
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(20 * time.Millisecond) {
		var st agentprotocol.DeviceAssistState
		r := f.do(agentprotocol.DeviceAssistRead, map[string]string{"id": assistID})
		if err := json.Unmarshal(r.Data, &st); err != nil {
			f.Fatal(err)
		}
		if !st.Active {
			return st.Ended
		}
		if time.Now().After(end) {
			f.Fatal("it did not end")
		}
	}
}

// started asks, and returns what Core learns after a yes.
func (f *assistFixture) started() agentprotocol.DeviceAssistState {
	f.Helper()
	r := f.ask()
	var st agentprotocol.DeviceAssistState
	if r.State != agentprotocol.DeviceOK || json.Unmarshal(r.Data, &st) != nil || !st.Active || st.User != "sam" || len(st.Password) != 8 || st.Port < 1024 {
		f.Fatalf("%+v", r)
	}
	return st
}

// TestAssistSession: after a yes the screen is served to one connection,
// reachable through the agent once, until the person closes the window.
func TestAssistSession(t *testing.T) {
	f := assisted(t)
	st := f.started()
	for _, argv := range f.argv {
		if strings.Contains(strings.Join(argv, " "), st.Password) {
			t.Fatal("the password is on a command line:", argv)
		}
	}
	if left, _ := os.ReadDir(f.c.hostScriptDir()); len(left) != 0 {
		t.Fatal("the password's file is still there")
	}
	if conn, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(st.Port)); err == nil {
		conn.Close()
		t.Fatal("something listens on the screen's port")
	}
	if r := f.ask(); r.Code != "busy" {
		t.Fatalf("a second question: %+v", r)
	}
	if r := f.do(agentprotocol.DeviceAssistRead, map[string]string{"id": assistID}); strings.Contains(string(r.Data), st.Password) {
		t.Fatal("the password was told twice")
	}
	if _, ok, _ := f.c.assistTunnel(st.Port + 1); ok {
		t.Fatal("another port is the screen's")
	}
	conn, ok, err := f.c.assistTunnel(st.Port)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	hello := make([]byte, 12)
	if _, err := io.ReadFull(conn, hello); err != nil || string(hello) != "RFB 003.008\n" {
		t.Fatalf("%q %v", hello, err)
	}
	if _, ok, err := f.c.assistTunnel(st.Port); !ok || err == nil {
		t.Fatal("the screen opened twice")
	}
	// Another session's ID ends nothing.
	f.do(agentprotocol.DeviceAssistStop, map[string]string{"id": strings.Replace(assistID, "1", "2", 1)})
	if f.c.assist.current.Active != true {
		t.Fatal("ended by another session's ID")
	}
	// The person closes the window.
	if err := os.WriteFile(f.stop, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if why := f.ended(); why != "stopped" {
		t.Fatal("ended:", why)
	}
	if _, err := conn.Read(hello); err == nil {
		t.Fatal("the connection is still open")
	}
	if _, ok, _ := f.c.assistTunnel(st.Port); ok {
		t.Fatal("a tunnel opened after the end")
	}
}

// TestAssistEnds: the session ends with the bar, with a bar that hangs, and
// with the one connection to the screen.
func TestAssistEnds(t *testing.T) {
	for _, bar := range []string{"bar", "bar-silent"} {
		t.Run(bar, func(t *testing.T) {
			f := assisted(t)
			f.bar = bar
			if bar == "bar-silent" {
				assistSilence = 30 * time.Second
			}
			f.started()
			if err := os.WriteFile(f.stop+"-"+bar, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if why := f.ended(); why != "stopped" {
				t.Fatal("ended:", why)
			}
		})
	}
	t.Run("connection", func(t *testing.T) {
		f := assisted(t)
		conn, _, err := f.c.assistTunnel(f.started().Port)
		if err != nil {
			t.Fatal(err)
		}
		conn.Close()
		if why := f.ended(); why != "closed" {
			t.Fatal("ended:", why)
		}
	})
}

// TestWorkstationRestart: people at a workstation are told and get time to
// save; a server restarts at once.
func TestWorkstationRestart(t *testing.T) {
	for _, x := range []struct{ profile, want string }{
		{agentprotocol.ProfileServer, "systemctl --no-block reboot"},
		{agentprotocol.ProfileWorkstation, "shutdown -r +5 "},
	} {
		var ran string
		c := &Client{goos: "linux", config: Config{Profile: x.profile, HostRoot: "/", OSUpdates: true}, osCommand: func(ctx context.Context, name string, args ...string) *exec.Cmd {
			ran = name + " " + strings.Join(args, " ")
			return exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
		}}
		if err := c.osReboot(context.Background(), io.Discard); err != nil || !strings.HasPrefix(ran, x.want) {
			t.Errorf("%s: ran %q, %v", x.profile, ran, err)
		}
	}
}

// TestNoRealRestart: without a stand-in, a test restarts nothing, whatever
// system it runs on and whichever one it forgets to name.
func TestNoRealRestart(t *testing.T) {
	for _, goos := range []string{"", "linux", "darwin", "windows"} {
		if goos == "windows" && runtime.GOOS != "windows" {
			continue
		}
		c := &Client{goos: goos, config: Config{HostRoot: "/", OSUpdates: true}}
		if err := c.osReboot(context.Background(), io.Discard); !errors.Is(err, winps.ErrTest) {
			t.Errorf("%q: %v", goos, err)
		}
	}
}
