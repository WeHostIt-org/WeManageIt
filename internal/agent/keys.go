package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

var keyID = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// keys lists, rotates or removes a repository's restic keys.
func (c *Client) keys(ctx context.Context, spec agentprotocol.Backup) agentprotocol.BackupKeysResult {
	res := agentprotocol.BackupKeysResult{Keys: []agentprotocol.BackupKey{}}
	if len(spec.Destinations) != 1 || spec.Keys == nil {
		res.Error = "Invalid key request"
		return res
	}
	d := spec.Destinations[0]
	restic, err := c.resticBinary()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	run := func(env []string, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, restic, args...)
		platform.IsolateCommand(cmd)
		cmd.Env = env
		limitRestic(cmd)
		cmd.WaitDelay = 5 * time.Second
		var stdout, stderr tail
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			if msg := lastLine(stderr.String()); msg != "" {
				return "", errors.New(msg)
			}
			return "", err
		}
		return stdout.String(), nil
	}
	list := func(env []string) ([]agentprotocol.BackupKey, error) {
		out, err := run(env, "key", "list", "--json", "--no-lock")
		if err != nil {
			return nil, err
		}
		var raw []struct {
			ID       string `json:"id"`
			UserName string `json:"userName"`
			HostName string `json:"hostName"`
			Created  string `json:"created"`
			Current  bool   `json:"current"`
		}
		if err := json.Unmarshal([]byte(out), &raw); err != nil {
			return nil, errors.New("restic listed the keys in a form the agent does not read")
		}
		keys := make([]agentprotocol.BackupKey, len(raw))
		for i, k := range raw {
			keys[i] = agentprotocol.BackupKey{ID: k.ID, User: k.UserName, Host: k.HostName, Created: k.Created, Current: k.Current}
		}
		return keys, nil
	}
	current := func(keys []agentprotocol.BackupKey) string {
		for _, k := range keys {
			if k.Current {
				return k.ID
			}
		}
		return ""
	}
	switch spec.Keys.Op {
	case "list":
		res.Keys, err = list(env)
	case "remove":
		if !keyID.MatchString(spec.Keys.KeyID) {
			res.Error = "Invalid key ID"
			return res
		}
		keys, lerr := list(env)
		if err = lerr; err == nil {
			found := false
			for _, k := range keys {
				if strings.HasPrefix(k.ID, spec.Keys.KeyID) {
					found = true
					if k.Current {
						err = errors.New("This is the key WeManageIt opens the repository with; rotate it instead")
					}
				}
			}
			if !found && err == nil {
				err = errors.New("The repository has no such key")
			}
		}
		if err == nil {
			if _, err = run(env, "key", "remove", spec.Keys.KeyID); err == nil {
				res.Removed = spec.Keys.KeyID
				res.Keys, err = list(env)
			}
		}
	case "rotate":
		if len(spec.Keys.NewPassword) < 12 {
			res.Error = "The new password must have at least 12 characters"
			return res
		}
		var before []agentprotocol.BackupKey
		if before, err = list(env); err != nil {
			break
		}
		old := current(before)
		dir, derr := os.MkdirTemp(filepath.Dir(c.config.StateFile), "key-")
		if derr != nil {
			res.Error = "Could not prepare the new key: " + derr.Error()
			return res
		}
		defer os.RemoveAll(dir)
		file := filepath.Join(dir, "password")
		if err = os.WriteFile(file, []byte(spec.Keys.NewPassword), 0600); err != nil {
			break
		}
		if _, err = run(env, "key", "add", "--new-password-file", file); err != nil {
			err = errors.New("Adding the new key failed: " + err.Error())
			break
		}
		// The new password must open the repository before the old key goes.
		next := make([]string, 0, len(env))
		for _, kv := range env {
			if !strings.HasPrefix(kv, "RESTIC_PASSWORD=") {
				next = append(next, kv)
			}
		}
		next = append(next, "RESTIC_PASSWORD="+spec.Keys.NewPassword)
		after, lerr := list(next)
		if lerr != nil || current(after) == "" || current(after) == old {
			res.Added = "unknown"
			err = errors.New("The new key was added but could not be confirmed; both passwords may open the repository")
			break
		}
		res.Added = current(after)
		if _, err = run(next, "key", "remove", old); err != nil {
			err = errors.New("The new key works, but removing the old one failed (both passwords open the repository): " + err.Error())
			res.Keys = after
			break
		}
		res.Removed = old
		res.Keys, err = list(next)
	default:
		res.Error = "Unknown key operation"
		return res
	}
	if err != nil {
		res.Error = err.Error()
	}
	if res.Keys == nil {
		res.Keys = []agentprotocol.BackupKey{}
	}
	return res
}
