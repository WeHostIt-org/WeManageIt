package agent

import (
	"errors"
	"os/exec"
	"os/user"
)

// On Windows (development only) scripts run as the agent's own user.
func hostScriptOwn(string, *user.User) error { return nil }

func hostScriptCredential(_ *exec.Cmd, u *user.User) error {
	current, err := user.Current()
	if err != nil || current.Uid != u.Uid {
		return errors.New("Host Scripts run as another user only on Linux and macOS")
	}
	return nil
}
