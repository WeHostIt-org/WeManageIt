package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"path"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// browseLimit bounds the entries one listing returns.
const browseLimit = 5000

// browse lists one directory of a snapshot in the first destination, as
// restic names its paths, without locking the repository.
func (c *Client) browse(ctx context.Context, spec agentprotocol.Backup) agentprotocol.BackupListing {
	l := agentprotocol.BackupListing{Entries: []agentprotocol.BackupEntry{}}
	if len(spec.Destinations) != 1 || spec.Browse == nil {
		l.Error = "Invalid listing"
		return l
	}
	d, b := spec.Destinations[0], spec.Browse
	dir := b.Path
	if dir == "" {
		dir = "/"
	}
	if !snapshotPattern.MatchString(b.Snapshot) || b.Snapshot == "latest" {
		l.Error = "Choose a snapshot by its ID"
		return l
	}
	if !strings.HasPrefix(dir, "/") || path.Clean(dir) != dir || strings.ContainsAny(dir, "\x00\r\n") {
		l.Error = "Choose an absolute directory in the snapshot, such as /srv/app"
		return l
	}
	restic, err := c.resticBinary()
	if err != nil {
		l.Error = err.Error()
		return l
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		l.Error = err.Error()
		return l
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, restic, "ls", "--json", "--no-lock", b.Snapshot, dir)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 5*time.Second
	limitRestic(cmd)
	var stderr tail
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		l.Error = "Could not start restic: " + err.Error()
		return l
	}
	// Listing a directory names the directory itself first; the root has
	// no node of its own.
	found := dir == "/"
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var n struct {
			Struct      string   `json:"struct_type"`
			ID          string   `json:"id"`
			Time        string   `json:"time"`
			Host        string   `json:"hostname"`
			Paths       []string `json:"paths"`
			Name        string   `json:"name"`
			Type        string   `json:"type"`
			Path        string   `json:"path"`
			Size        int64    `json:"size"`
			Permissions string   `json:"permissions"`
			ModTime     string   `json:"mtime"`
			UID         int      `json:"uid"`
			GID         int      `json:"gid"`
			User        string   `json:"user"`
			Group       string   `json:"group"`
			Link        string   `json:"linktarget"`
		}
		if json.Unmarshal(scanner.Bytes(), &n) != nil {
			continue
		}
		switch {
		case n.Struct == "snapshot":
			l.ID, l.Time, l.Host, l.Paths = n.ID, n.Time, n.Host, n.Paths
		case n.Struct == "node" && n.Path == dir:
			found = n.Type == "dir"
		case n.Struct != "node":
		case len(l.Entries) == browseLimit:
			l.Truncated = true
		default:
			l.Entries = append(l.Entries, agentprotocol.BackupEntry{Name: n.Name, Type: n.Type, Path: n.Path, Size: n.Size, Mode: n.Permissions,
				ModTime: n.ModTime, UID: n.UID, GID: n.GID, User: n.User, Group: n.Group, Link: n.Link})
		}
	}
	// Past the limit, the rest of the listing is read and dropped.
	_, _ = io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		l.Error = failure(stderr.String(), err)
		l.Entries = []agentprotocol.BackupEntry{}
	} else if l.ID == "" {
		l.Error = "restic listed nothing; the snapshot may not exist"
	} else if !found {
		l.Missing = true
	}
	l.Error = newRedactor(io.Discard, destinationSecrets(d)).redact(l.Error)
	return l
}
