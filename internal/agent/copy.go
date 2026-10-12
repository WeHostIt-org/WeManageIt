package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

var (
	copiedLine  = regexp.MustCompile(`(?m)^snapshot [0-9a-f]+ saved`)
	skippedLine = regexp.MustCompile(`(?m)^skipping (source )?snapshot [0-9a-f]+`)
)

// copySnapshots copies snapshots from Copy.From into the first destination
// with restic copy. It adds what the destination lacks and never deletes:
// snapshots forgotten in the source stay in the destination.
func (c *Client) copySnapshots(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if spec.Copy == nil || len(spec.Destinations) != 1 {
		return errors.New("Invalid copy")
	}
	target, source := spec.Destinations[0], spec.Copy.From
	secrets := append(destinationSecrets(target), destinationSecrets(source)...)
	out := newRedactor(raw, secrets)
	res := agentprotocol.BackupCopyResult{}
	finish := func(err error) error {
		if err != nil {
			res.Status, res.Error = "failed", out.redact(err.Error())
			fmt.Fprintf(out, "Copy failed: %s\n", res.Error)
		}
		return resultLine(raw, res)
	}
	restic, err := c.resticBinary()
	if err != nil {
		return finish(err)
	}
	env, cleanupTarget, err := c.resticEnv(target)
	if err != nil {
		return finish(err)
	}
	defer cleanupTarget()
	from, cleanupSource, err := c.resticEnv(source)
	if err != nil {
		return finish(err)
	}
	defer cleanupSource()
	// What the source holds now, to tell copied from already there.
	sourceSnapshots, listErr := resticSnapshots(ctx, restic, from)
	if listErr != "" {
		return finish(fmt.Errorf("Could not list %s: %s", source.Name, listErr))
	}
	wanted := len(sourceSnapshots)
	if len(spec.Copy.Snapshots) > 0 {
		wanted = len(spec.Copy.Snapshots)
	}
	if env, err = copyEnv(env, from); err != nil {
		return finish(err)
	}
	// An empty target is created with the source's chunker parameters, so
	// copied data deduplicates as it did in the source.
	switch state, message := checkRepository(ctx, restic, env); state {
	case "ready":
	case "uninitialized":
		cmd := exec.CommandContext(ctx, restic, "init", "--quiet", "--copy-chunker-params")
		platform.IsolateCommand(cmd)
		var stderr tail
		cmd.Env, cmd.Stderr, cmd.WaitDelay = env, &stderr, 10*time.Second
		limitRestic(cmd)
		if err := cmd.Run(); err != nil {
			return finish(fmt.Errorf("Could not create %s: %s", target.Name, failure(stderr.String(), err)))
		}
		fmt.Fprintf(out, "Created %s with %s's chunker parameters.\n", target.Name, source.Name)
	default:
		return finish(fmt.Errorf("%s: %s", target.Name, message))
	}
	args := []string{"copy"}
	for _, id := range spec.Copy.Snapshots {
		if !snapshotPattern.MatchString(id) || id == "latest" {
			return finish(errors.New("Invalid snapshot ID"))
		}
		args = append(args, id)
	}
	fmt.Fprintf(out, "Copying snapshots from %s into %s.\n", source.Name, target.Name)
	var buf strings.Builder
	var stderr tail
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, io.MultiWriter(&buf, out), io.MultiWriter(&stderr, out), 10*time.Second
	limitRestic(cmd)
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			// What was saved stays; a later copy continues where this stopped.
			res.Copied = len(copiedLine.FindAllString(buf.String(), -1))
			return finish(fmt.Errorf("Canceled after copying %d snapshots; the next copy continues from there", res.Copied))
		}
		return finish(errors.New(failure(stderr.String(), err)))
	}
	text := buf.String()
	res.Status = "succeeded"
	res.Copied = len(copiedLine.FindAllString(text, -1))
	res.Skipped = max(len(skippedLine.FindAllString(text, -1)), wanted-res.Copied)
	fmt.Fprintf(out, "Copied %d snapshots; %d were already in %s.\n", res.Copied, res.Skipped, target.Name)
	return resultLine(raw, res)
}

// copyEnv adds the source repository to the destination's environment as
// restic copy's RESTIC_FROM_* variables. Both repositories share any other
// variable, so the same name with different values cannot work.
func copyEnv(target, source []string) ([]string, error) {
	have := map[string]string{}
	for _, kv := range target {
		k, v, _ := strings.Cut(kv, "=")
		have[k] = v
	}
	renamed := map[string]string{"RESTIC_REPOSITORY": "RESTIC_FROM_REPOSITORY", "RESTIC_PASSWORD": "RESTIC_FROM_PASSWORD",
		"RESTIC_PASSWORD_FILE": "RESTIC_FROM_PASSWORD_FILE", "RESTIC_REPOSITORY_FILE": "RESTIC_FROM_REPOSITORY_FILE"}
	out := append([]string{}, target...)
	for _, kv := range source {
		k, v, _ := strings.Cut(kv, "=")
		if to, ok := renamed[k]; ok {
			out = append(out, to+"="+v)
			continue
		}
		if old, ok := have[k]; ok {
			if old != v && k != "RESTIC_CACHE_DIR" && !strings.HasPrefix(k, "WMI_RESTIC_LIMIT") {
				return nil, fmt.Errorf("The two repositories need different values of %s; restic copy can use only one, so copy between them through a server where one is reachable without it", k)
			}
			continue
		}
		out = append(out, kv)
	}
	return out, nil
}
