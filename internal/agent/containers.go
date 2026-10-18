package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// notData starts the reason of a mount a container capture keeps as it is
// rather than copying: a socket, a device or tmpfs. It is not a skipped
// source.
const notData = "Not data: "

// excused reports whether an item that is not protected was left out on
// purpose, so the run is not partial because of it.
func excused(reason string) bool {
	return reason == leftOut || strings.HasPrefix(reason, notData)
}

// stageDir is a capture's private staging directory for manifests and
// Compose files, emptied first. It is beside the agent identity, so it is
// at the same path every run and deduplicates.
func (c *Client) stageDir(policy, source string) (string, error) {
	dir := filepath.Join(filepath.Dir(c.config.StateFile), "backup-staging", safeName(policy), safeName(source))
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '_'
	}, s)
}

// resolveContainer finds what a container source covers now: the
// container's configuration and each of its mounts.
func (c *Client) resolveContainer(ctx context.Context, s agentprotocol.BackupSource) ([]backupUnit, []agentprotocol.BackupItem) {
	fail := func(reason string) ([]backupUnit, []agentprotocol.BackupItem) {
		return nil, []agentprotocol.BackupItem{{Source: s.Name, Kind: "container", Target: s.Container, Reason: reason}}
	}
	if s.Consistency == "exec" && !c.config.BackupCommands {
		return fail("Commands are not enabled on this server, so the container's pre and post commands cannot run. Restart the agent with -backup-commands")
	}
	ct, err := c.inspectContainer(ctx, s.Container)
	if err != nil {
		return fail(err.Error())
	}
	if s.Consistency == "exec" && !ct.State.Running && len(s.PreExec) > 0 {
		return fail("The container is not running, so its pre command cannot run")
	}
	capture := randomID()
	items := []agentprotocol.BackupItem{{Source: s.Name, Kind: "container", Target: ct.Name + " configuration", Protected: true}}
	u := backupUnit{source: s, target: ct.Name, container: ct, capture: capture, part: "data"}
	for _, m := range c.classifyMounts(ct) {
		item := agentprotocol.BackupItem{Source: s.Name, Kind: "container", Target: ct.Name + " " + m.Destination, Path: m.Source}
		if m.Data {
			item.Path, item.Protected = m.SnapshotPath, true
			u.paths = append(u.paths, m.seen)
		} else {
			item.Reason = m.Reason
		}
		items = append(items, item)
		u.mounts = append(u.mounts, m.ManifestMount)
	}
	units := []backupUnit{u}
	if s.IncludeImage {
		items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "container", Target: ct.Name + " image " + ct.Config.Image, Protected: true})
		units = append(units, backupUnit{source: s, target: ct.Name + " image", container: ct, capture: capture, part: "image"})
	}
	return units, items
}

type classifiedMount struct {
	agentprotocol.ManifestMount
	seen string
}

// classifyMounts says which of a container's mounts are data the capture
// copies, and where the agent reads them.
func (c *Client) classifyMounts(ct *containerInspect) []classifiedMount {
	out := []classifiedMount{}
	for _, m := range ct.Mounts {
		cm := classifiedMount{ManifestMount: agentprotocol.ManifestMount{Type: m.Type, Name: m.Name, Driver: m.Driver, Source: m.Source, Destination: m.Destination, ReadOnly: !m.RW}}
		switch {
		case m.Type != "volume" && m.Type != "bind":
			cm.Reason = notData + m.Type + " mount"
		case m.Source == "":
			cm.Reason = fmt.Sprintf("Docker reports no data directory for this volume (driver %s)", m.Driver)
		default:
			seen, _, err := c.translate(m.Source)
			if err != nil {
				cm.Reason = err.Error()
				break
			}
			info, err := os.Stat(seen)
			switch {
			case err != nil:
				cm.Reason = readable(seen)
				if errors.Is(statErr(seen), os.ErrNotExist) && m.Type == "volume" {
					cm.Reason = "Its data at " + seen + " is not visible to the agent. When the agent runs in a container, mount /var/lib/docker/volumes into it at the same path"
				}
			case !info.IsDir() && !info.Mode().IsRegular():
				cm.Reason = notData + "a socket, device or other special file, kept as it is"
			default:
				if cm.Reason = readable(seen); cm.Reason == "" {
					cm.Data, cm.seen, cm.SnapshotPath = true, seen, treePath(seen)
				}
			}
		}
		out = append(out, cm)
	}
	return out
}

// containerManifest builds a capture's manifest and stages it, with the
// container's Compose files, in dir. It returns the manifest's path.
func (c *Client) containerManifest(spec agentprotocol.Backup, u backupUnit, dir string) (string, error) {
	ct := u.container
	m := agentprotocol.ContainerManifest{
		Version: 1, Capture: u.capture, Name: ct.Name, ID: ct.ID, Host: spec.Host, CapturedAt: time.Now().UTC().Format(time.RFC3339),
		Image: ct.Config.Image, ImageID: ct.Image, Consistency: consistency(u.source), Running: ct.State.Running, Mounts: u.mounts,
		Networks: []string{}, Labels: ct.Config.Labels, Inspect: ct.Raw, RepoDigests: []string{},
	}
	if m.Labels == nil {
		m.Labels = map[string]string{}
	}
	for name := range ct.NetworkSettings.Networks {
		m.Networks = append(m.Networks, name)
	}
	sort.Strings(m.Networks)
	if u.imageInfo != nil {
		m.RepoDigests, m.Architecture = u.imageInfo.RepoDigests, u.imageInfo.Architecture
	}
	if u.source.IncludeImage {
		m.ImageFile = "/" + imageFilename(ct.Name)
	}
	if project := ct.Config.Labels["com.docker.compose.project"]; project != "" {
		cp := &agentprotocol.ManifestCompose{Project: project, Service: ct.Config.Labels["com.docker.compose.service"], WorkingDir: ct.Config.Labels["com.docker.compose.project.working_dir"], ConfigFiles: []string{}, Staged: map[string]string{}}
		files := []string{}
		for _, f := range strings.Split(ct.Config.Labels["com.docker.compose.project.config_files"], ",") {
			if f = strings.TrimSpace(f); f != "" {
				files = append(files, f)
			}
		}
		cp.ConfigFiles = slices.Clone(files)
		if env := ct.Config.Labels["com.docker.compose.project.environment_file"]; env != "" {
			files = append(files, env)
		} else if cp.WorkingDir != "" {
			files = append(files, filepath.Join(cp.WorkingDir, ".env"))
		}
		if err := os.MkdirAll(filepath.Join(dir, "compose"), 0o700); err != nil {
			return "", err
		}
		for i, f := range files {
			seen, _, err := c.translate(f)
			if err != nil {
				continue
			}
			b, err := os.ReadFile(seen)
			if err != nil || len(b) > 16<<20 {
				continue
			}
			staged := filepath.Join(dir, "compose", fmt.Sprintf("%d-%s", i, safeName(filepath.Base(f))))
			if os.WriteFile(staged, b, 0o600) == nil {
				cp.Staged[f] = treePath(staged)
			}
		}
		m.Compose = cp
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, "container.json")
	return p, os.WriteFile(p, b, 0o600)
}

func consistency(s agentprotocol.BackupSource) string {
	if s.Consistency == "" {
		return "none"
	}
	return s.Consistency
}

func imageFilename(container string) string { return safeName(container) + ".image.tar" }

type imageInfo struct {
	RepoDigests  []string
	Architecture string
}

// backupContainer saves a container capture's data and manifest to every
// ready destination, with the container made consistent around the copy
// as its source says. Pause and stop are always undone.
func (c *Client) backupContainer(ctx context.Context, restic string, spec agentprotocol.Backup, u *backupUnit, ready []readyDestination, out io.Writer) []agentprotocol.BackupSnapshot {
	ct, s := u.container, u.source
	failed := func(msg string) []agentprotocol.BackupSnapshot {
		fmt.Fprintf(out, "  %s\n", msg)
		list := make([]agentprotocol.BackupSnapshot, len(ready))
		for i := range list {
			list[i] = agentprotocol.BackupSnapshot{Source: s.Name, Target: u.target, Status: "failed", Error: msg}
		}
		return list
	}
	var img imageInfo
	if c.dockerJSON(ctx, "GET", "/images/"+url.PathEscape(ct.Image)+"/json", nil, &img) == nil {
		u.imageInfo = &img
	}
	dir, err := c.stageDir(spec.Policy, s.Name)
	if err != nil {
		return failed("Could not prepare the capture: " + err.Error())
	}
	manifest, err := c.containerManifest(spec, *u, dir)
	if err != nil {
		return failed("Could not write the container's manifest: " + err.Error())
	}
	env := []string{"WMI_BACKUP_POLICY=" + spec.Name, "WMI_BACKUP_CONTAINER=" + ct.Name}
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	exec := func(phase string, cmd []string) error {
		if len(cmd) == 0 {
			return nil
		}
		fmt.Fprintf(out, "Running the %s command in %s: %s\n", phase, ct.Name, strings.Join(cmd, " "))
		execCtx, cancel := context.WithTimeout(ctx, execTimeout(s))
		defer cancel()
		code, err := c.dockerExec(execCtx, ct.ID, cmd, append(env, "WMI_BACKUP_PHASE="+phase), out)
		switch {
		case err != nil:
			return fmt.Errorf("The %s command could not run in %s: %v", phase, ct.Name, err)
		case code != 0:
			return fmt.Errorf("The %s command exited with status %d in %s", phase, code, ct.Name)
		}
		return nil
	}
	if s.Consistency == "exec" {
		if err := exec("pre", s.PreExec); err != nil {
			return failed(err.Error() + "; nothing was saved")
		}
	}
	undo := func() error { return nil }
	if ct.State.Running && !ct.State.Paused {
		switch s.Consistency {
		case "pause":
			fmt.Fprintf(out, "Pausing %s for the copy.\n", ct.Name)
			if err := c.dockerJSON(ctx, "POST", "/containers/"+ct.ID+"/pause", nil, nil); err != nil {
				return failed("Could not pause " + ct.Name + ": " + err.Error() + "; nothing was saved")
			}
			undo = func() error {
				return c.dockerJSON(context.WithoutCancel(ctx), "POST", "/containers/"+ct.ID+"/unpause", nil, nil)
			}
		case "stop":
			fmt.Fprintf(out, "Stopping %s for the copy.\n", ct.Name)
			if err := c.dockerJSON(ctx, "POST", "/containers/"+ct.ID+"/stop?t=30", nil, nil); err != nil {
				return failed("Could not stop " + ct.Name + ": " + err.Error() + "; nothing was saved")
			}
			undo = func() error {
				return c.dockerJSON(context.WithoutCancel(ctx), "POST", "/containers/"+ct.ID+"/start", nil, nil)
			}
		}
	}
	paths := append([]string{dir}, u.paths...)
	snapshots := []agentprotocol.BackupSnapshot{}
	for _, r := range ready {
		fmt.Fprintf(out, "Saving container %s to %s.\n", ct.Name, r.dest.Name)
		args := append(snapshotArgs(spec, *u), "--tag", agentprotocol.TagManifest+treePath(manifest), "--exclude-caches")
		for _, e := range spec.Excludes {
			args = append(args, "--exclude", e)
		}
		snap := runRestic(ctx, restic, r.env, append(append(args, "--"), paths...), nil, out)
		snap.Source, snap.Target = s.Name, u.target
		snapshots = append(snapshots, snap)
	}
	if err := undo(); err != nil {
		msg := "Could not resume " + ct.Name + " after the copy: " + err.Error()
		fmt.Fprintf(out, "  %s\n", msg)
		markIncomplete(snapshots, msg)
	} else if s.Consistency == "pause" || s.Consistency == "stop" {
		fmt.Fprintf(out, "Resumed %s.\n", ct.Name)
	}
	if s.Consistency == "exec" {
		if err := exec("post", s.PostExec); err != nil {
			fmt.Fprintf(out, "  %s\n", err)
			markIncomplete(snapshots, err.Error())
		}
	}
	return snapshots
}

// markIncomplete keeps saved snapshots but makes the run partial, saying
// why.
func markIncomplete(snapshots []agentprotocol.BackupSnapshot, msg string) {
	for i := range snapshots {
		if snapshots[i].Status == "saved" {
			snapshots[i].Status, snapshots[i].Error = "incomplete", msg
		}
	}
}

func execTimeout(s agentprotocol.BackupSource) time.Duration {
	if s.Timeout > 0 {
		return time.Duration(s.Timeout) * time.Second
	}
	return 300 * time.Second
}

// backupImage streams a container's image (docker save) into every ready
// destination at once, without staging it on disk.
func (c *Client) backupImage(ctx context.Context, restic string, spec agentprotocol.Backup, u backupUnit, ready []readyDestination, out io.Writer) []agentprotocol.BackupSnapshot {
	ct := u.container
	name := imageFilename(ct.Name)
	fmt.Fprintf(out, "Saving the image %s of %s as %s.\n", ct.Config.Image, ct.Name, name)
	args := append(snapshotArgs(spec, u), "--stdin", "--stdin-filename", name)
	return c.streamSnapshots(ctx, restic, ready, args, u, out, func(ctx context.Context, w io.Writer) string {
		body, err := c.dockerStream(ctx, "GET", "/images/"+url.PathEscape(ct.Image)+"/get", nil, "")
		if err != nil {
			return "Could not export the image: " + err.Error() + "; nothing was saved"
		}
		defer body.Close()
		if _, err = io.Copy(w, body); err != nil {
			return "The image export stopped: " + err.Error() + "; nothing was saved"
		}
		return ""
	})
}
