package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// forget runs restic forget for a policy's snapshots with its keep options:
// for real, or as a dry run that changes nothing. Snapshots in r.Hold are
// marked Held wherever they appear.
func forget(ctx context.Context, restic string, env []string, policy string, r agentprotocol.BackupRetention, dryRun bool, stderr io.Writer) (keep, remove []agentprotocol.BackupForgetItem, err error) {
	args := []string{"forget", "--json", "--tag", "wmi:policy:" + policy, "--group-by", "host,paths"}
	if dryRun {
		args = append(args, "--dry-run")
	}
	args = append(args, retentionArgs(r)...)
	var stdout bytes.Buffer
	var errs tail
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, &stdout, io.MultiWriter(&errs, stderr), 10*time.Second
	limitRestic(cmd)
	if err := cmd.Run(); err != nil {
		return nil, nil, errors.New(failure(errs.String(), err))
	}
	var groups []struct {
		Keep   []snapshotJSON `json:"keep"`
		Remove []snapshotJSON `json:"remove"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &groups); err != nil {
		return nil, nil, errors.New("restic reported retention in a form the agent does not read")
	}
	keep, remove = []agentprotocol.BackupForgetItem{}, []agentprotocol.BackupForgetItem{}
	held := func(id string) bool {
		return slices.ContainsFunc(r.Hold, func(h string) bool { return h != "" && (h == id || strings.HasPrefix(id, h)) })
	}
	for _, g := range groups {
		for _, s := range g.Keep {
			keep = append(keep, agentprotocol.BackupForgetItem{ID: s.ID, Time: s.Time, Paths: s.Paths, Held: held(s.ID)})
		}
		for _, s := range g.Remove {
			remove = append(remove, agentprotocol.BackupForgetItem{ID: s.ID, Time: s.Time, Paths: s.Paths, Held: held(s.ID)})
		}
	}
	return keep, remove, nil
}

type snapshotJSON struct {
	ID    string   `json:"id"`
	Time  string   `json:"time"`
	Paths []string `json:"paths"`
}

// previewRetention reports what retention would keep and forget in each
// destination, changing nothing. Held snapshots in the forget list are
// reported as kept.
func (c *Client) previewRetention(ctx context.Context, spec agentprotocol.Backup) []agentprotocol.BackupRetentionPreview {
	out := []agentprotocol.BackupRetentionPreview{}
	restic, rerr := c.resticBinary()
	for _, d := range spec.Destinations {
		p := agentprotocol.BackupRetentionPreview{ID: d.ID, Name: d.Name, Keep: []agentprotocol.BackupForgetItem{}, Remove: []agentprotocol.BackupForgetItem{}}
		switch {
		case spec.Retention == nil:
			p.Reason = "The policy keeps every snapshot"
		case d.Immutability != "":
			p.Reason = "The repository is " + d.Immutability + ": its storage refuses deletions, so nothing is forgotten"
		case rerr != nil:
			p.Error = rerr.Error()
		}
		if p.Reason != "" || p.Error != "" {
			out = append(out, p)
			continue
		}
		env, cleanup, err := c.resticEnv(d)
		if err != nil {
			p.Error = err.Error()
			out = append(out, p)
			continue
		}
		keep, remove, err := forget(ctx, restic, env, spec.Policy, *spec.Retention, true, io.Discard)
		cleanup()
		if err != nil {
			secrets := []string{d.Password}
			for _, v := range d.Env {
				secrets = append(secrets, v)
			}
			p.Error = newRedactor(io.Discard, secrets).redact(err.Error())
			out = append(out, p)
			continue
		}
		p.Keep = keep
		for _, s := range remove {
			if s.Held {
				p.Keep = append(p.Keep, s)
			} else {
				p.Remove = append(p.Remove, s)
			}
		}
		out = append(out, p)
	}
	return out
}
