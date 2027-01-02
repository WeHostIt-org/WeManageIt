//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
)

func hostScriptIDs(u *user.User) (int, int, error) {
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(u.Gid)
	return uid, gid, err
}

// hostScriptOwn gives the run's user the script file.
func hostScriptOwn(file string, u *user.User) error {
	uid, gid, err := hostScriptIDs(u)
	if err != nil || uid == os.Getuid() {
		return err
	}
	return os.Chown(file, uid, gid)
}

// hostScriptCredential runs cmd as u, where it is not the agent's user.
func hostScriptCredential(cmd *exec.Cmd, u *user.User) error {
	uid, gid, err := hostScriptIDs(u)
	if err != nil || uid == os.Getuid() {
		return err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cred := &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	// The user's supplementary groups, as a login would have them.
	if ids, err := u.GroupIds(); err == nil {
		for _, id := range ids {
			if g, err := strconv.Atoi(id); err == nil {
				cred.Groups = append(cred.Groups, uint32(g))
			}
		}
	}
	cmd.SysProcAttr.Credential = cred
	return nil
}

// hostScriptSystemEnv is the environment Windows programs need; nil here.
func hostScriptSystemEnv() []string { return nil }

func runHostScriptProcess(cmd *exec.Cmd) error { return cmd.Run() }
