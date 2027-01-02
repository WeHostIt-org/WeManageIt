package agent

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"wemanageit/internal/platform"
)

// hostScriptOwn lets the account that a script runs as read its file, next
// to the access list of the agent's folder that it inherits.
func hostScriptOwn(file string, u *user.User) error {
	sid, err := scriptSID(u.Username)
	if err != nil || sid == nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	old, _, err := sd.DACL()
	if err != nil {
		return err
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{AccessPermissions: windows.GENERIC_READ | windows.GENERIC_EXECUTE, AccessMode: windows.GRANT_ACCESS,
		Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_USER, TrusteeValue: windows.TrusteeValueFromSID(sid)}}}, old)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(file, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// scriptSID is the account's identifier, or nil for the agent's own.
func scriptSID(name string) (*windows.SID, error) {
	switch name {
	case "localservice":
		return windows.CreateWellKnownSid(windows.WinLocalServiceSid)
	case "networkservice":
		return windows.CreateWellKnownSid(windows.WinNetworkServiceSid)
	}
	return nil, nil
}

var logonUser = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")

// hostScriptCredential starts cmd as one of Windows' service accounts, which
// have no password. SYSTEM is who the agent itself runs as.
func hostScriptCredential(cmd *exec.Cmd, u *user.User) error {
	if u.Username == "system" {
		return nil
	}
	name, err := windows.UTF16PtrFromString(map[string]string{"localservice": "LocalService", "networkservice": "NetworkService"}[u.Username])
	if err != nil {
		return err
	}
	domain, err := windows.UTF16PtrFromString("NT AUTHORITY")
	if err != nil {
		return err
	}
	const service, usual = 5, 0
	var token windows.Token
	if ok, _, err := logonUser.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(domain)), 0, service, usual, uintptr(unsafe.Pointer(&token))); ok == 0 {
		return fmt.Errorf("Windows did not let the agent start a program as %s: %w", u.Username, err)
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Token = syscall.Token(token)
	return nil
}

// hostScriptSystemEnv is the system's environment without what is the
// agent's own.
func hostScriptSystemEnv() []string {
	env := []string{}
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); !strings.HasPrefix(strings.ToUpper(name), "WMI_") {
			env = append(env, v)
		}
	}
	return env
}

// runHostScriptProcess runs cmd with all that it starts in one job, which
// ends with it.
func runHostScriptProcess(cmd *exec.Cmd) error {
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Token != 0 {
		defer cmd.SysProcAttr.Token.Close()
	}
	job, err := platform.NewJob()
	if err != nil {
		return err
	}
	defer job.Close()
	kill := cmd.Cancel
	cmd.Cancel = func() error {
		job.Close()
		return kill()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := job.AddID(cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("the script cannot be held together: %w", err)
	}
	return cmd.Wait()
}
