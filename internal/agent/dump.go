package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"path"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// dumpSnapshot streams a file of a snapshot, or a directory as a ZIP archive,
// from the first destination (restic dump), as restic writes it: nothing
// is staged on the server.
func (c *Client) dumpSnapshot(ctx context.Context, spec agentprotocol.Backup, out io.Writer, header http.Header) error {
	if len(spec.Destinations) != 1 || spec.Download == nil {
		return errors.New("Invalid download")
	}
	d, dl := spec.Destinations[0], spec.Download
	if !snapshotPattern.MatchString(dl.Snapshot) || dl.Snapshot == "latest" {
		return errors.New("Choose a snapshot by its ID")
	}
	if !strings.HasPrefix(dl.Path, "/") || path.Clean(dl.Path) != dl.Path || strings.ContainsAny(dl.Path, "\x00\r\n") {
		return errors.New("Choose an absolute path in the snapshot, such as /srv/app/config.yml")
	}
	restic, err := c.resticBinary()
	if err != nil {
		return err
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return err
	}
	args := []string{"dump", "--no-lock"}
	header.Set("Content-Type", "application/octet-stream")
	if dl.Archive {
		args = append(args, "--archive", "zip")
		header.Set("Content-Type", "application/zip")
	}
	cmd := exec.CommandContext(ctx, restic, append(args, dl.Snapshot, dl.Path)...)
	platform.IsolateCommand(cmd)
	var stderr tail
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, out, &stderr, 10*time.Second
	limitRestic(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("The download was canceled")
		}
		return errors.New(newRedactor(io.Discard, destinationSecrets(d)).redact(failure(stderr.String(), err)))
	}
	return nil
}
