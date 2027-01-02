package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/backupenv"
	"wemanageit/internal/platform"
)

// leftOut is the reason for a volume a policy leaves out on purpose; it is
// not a skipped source.
const leftOut = "Left out by the policy"

// backupUnit is one snapshot to take: a path source's readable paths, one
// volume, or one command.
type backupUnit struct {
	source agentprotocol.BackupSource
	target string
	volume string
	paths  []string
	// Container and machine captures: capture ties a capture's snapshots
	// together, part says which this is (data or image; files, layout or
	// disk).
	capture, part string
	container     *containerInspect
	mounts        []agentprotocol.ManifestMount
	imageInfo     *imageInfo
	machine       *machineCapture
	device        string
}

type dockerVolume struct {
	Name, Driver, Mountpoint string
}

// backup handles backup tasks. restic runs on this server and reads sources
// as the agent sees them, so an agent in a container needs the paths and
// /var/lib/docker/volumes mounted at the same paths.
func (c *Client) backup(ctx context.Context, task agentprotocol.Task, out io.Writer, header http.Header) error {
	if !c.config.Backups {
		return errors.New("Backups are not enabled on this server. Restart the agent with -backups")
	}
	var spec agentprotocol.Backup
	if json.Unmarshal(task.Body, &spec) != nil {
		return errors.New("Invalid backup")
	}
	// Storage that refuses deletions is never forgotten or pruned, whatever
	// Core asks.
	if agentprotocol.Deletes(task.Action) {
		for _, d := range spec.Destinations {
			if d.Immutability != "" {
				return fmt.Errorf("%s is %s: the agent does not delete snapshots there", d.Name, d.Immutability)
			}
		}
	}
	if task.Action == "check" || task.Action == "snapshots" || task.Action == "stats" || task.Action == "browse" || task.Action == "keys" || task.Action == "retention-preview" {
		var answer any
		switch task.Action {
		case "check":
			answer = c.checkDestinations(ctx, spec)
		case "retention-preview":
			answer = c.previewRetention(ctx, spec)
		case "snapshots":
			answer = c.listSnapshots(ctx, spec)
		case "browse":
			answer = c.browse(ctx, spec)
		case "keys":
			answer = c.keys(ctx, spec)
		default:
			answer = c.measure(ctx, spec)
		}
		body, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		header.Set("Content-Type", "application/json")
		_, err = out.Write(body)
		return err
	}
	switch task.Action {
	case "verify":
		return c.verify(ctx, spec, out)
	case "restore":
		return c.restore(ctx, spec, out)
	case "download":
		return c.dumpSnapshot(ctx, spec, out, header)
	case "restore-test":
		return c.restoreTest(ctx, spec, out)
	case "copy":
		return c.copySnapshots(ctx, spec, out)
	case "container-restore":
		return c.containerRestore(ctx, spec, out)
	case "machine-restore":
		return c.machineRestore(ctx, spec, out)
	case "machine-test":
		return c.machineTest(ctx, spec, out)
	case "machine-disks":
		if !c.config.Recovery && !c.config.MachineBackups {
			return errors.New("This server's agent runs neither in a recovery environment nor with -machine-backups")
		}
		disks, err := c.recoveryDisks(ctx)
		if err != nil {
			return err
		}
		body, err := json.Marshal(disks)
		if err != nil {
			return err
		}
		header.Set("Content-Type", "application/json")
		_, err = out.Write(body)
		return err
	}
	if len(spec.Sources) == 0 {
		return errors.New("Invalid backup")
	}
	units, items := c.resolveBackup(ctx, spec)
	switch task.Action {
	case "resolve":
		body, err := json.Marshal(items)
		if err != nil {
			return err
		}
		header.Set("Content-Type", "application/json")
		_, err = out.Write(body)
		return err
	case "run":
		return c.runBackup(ctx, spec, units, items, out)
	}
	return errors.New("Unknown backup action")
}

// resolveBackup finds what each source covers now: volumes are listed when
// the backup runs, so added and removed volumes need no agent restart.
func (c *Client) resolveBackup(ctx context.Context, spec agentprotocol.Backup) ([]backupUnit, []agentprotocol.BackupItem) {
	units, items := []backupUnit{}, []agentprotocol.BackupItem{}
	var (
		volumes    []dockerVolume
		volumesErr error
		listed     bool
	)
	list := func() ([]dockerVolume, error) {
		if !listed {
			volumes, volumesErr = c.volumes(ctx)
			listed = true
		}
		return volumes, volumesErr
	}
	addVolume := func(s agentprotocol.BackupSource, name string, all []dockerVolume) {
		item := agentprotocol.BackupItem{Source: s.Name, Kind: "volume", Target: name}
		i := slices.IndexFunc(all, func(v dockerVolume) bool { return v.Name == name })
		switch {
		case i < 0:
			item.Reason = "No volume with this name on this server"
		case all[i].Mountpoint == "":
			item.Reason = fmt.Sprintf("Docker reports no data directory for this volume (driver %s)", all[i].Driver)
		default:
			// Docker reports the host's directory; a backup mount covering
			// it says where the agent sees it.
			item.Path = all[i].Mountpoint
			if len(c.config.BackupMounts) > 0 {
				if seen, _, err := c.translate(item.Path); err == nil {
					item.Path = seen
				}
			}
			item.Reason = readable(item.Path)
			if errors.Is(statErr(item.Path), fs.ErrNotExist) {
				item.Reason = "Its data at " + item.Path + " is not visible to the agent. When the agent runs in a container, mount /var/lib/docker/volumes into it at the same path"
			}
		}
		item.Protected = item.Reason == ""
		items = append(items, item)
		if item.Protected {
			units = append(units, backupUnit{source: s, target: name, volume: name, paths: []string{item.Path}})
		}
	}
	for _, s := range spec.Sources {
		switch s.Kind {
		case "path":
			u := backupUnit{source: s, target: strings.Join(s.Paths, ", ")}
			for _, p := range s.Paths {
				item := agentprotocol.BackupItem{Source: s.Name, Kind: "path", Target: p, Path: p}
				if !filepath.IsAbs(p) && !hostAbsolute(p) {
					item.Reason = "Use an absolute path"
				} else if seen, _, err := c.translate(p); err != nil {
					item.Reason = err.Error()
				} else {
					item.Path, item.Reason = seen, readable(seen)
				}
				item.Protected = item.Reason == ""
				if item.Protected {
					u.paths = append(u.paths, item.Path)
				}
				items = append(items, item)
			}
			if len(u.paths) > 0 {
				units = append(units, u)
			}
		case "volume":
			all, err := list()
			if err != nil {
				items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "volume", Target: s.Volume, Reason: err.Error()})
				continue
			}
			addVolume(s, s.Volume, all)
		case "volumes":
			all, err := list()
			if err != nil {
				items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "volume", Target: "every volume", Reason: err.Error()})
				continue
			}
			if len(all) == 0 {
				items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "volume", Target: "every volume", Reason: "There are no volumes on this server"})
			}
			for _, v := range all {
				if slices.Contains(s.Skip, v.Name) {
					items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: "volume", Target: v.Name, Path: v.Mountpoint, Reason: leftOut})
					continue
				}
				addVolume(s, v.Name, all)
			}
		case "command":
			item := agentprotocol.BackupItem{Source: s.Name, Kind: "command", Target: s.Filename}
			if !c.config.BackupCommands {
				item.Reason = "Commands are not enabled on this server. Restart the agent with -backup-commands"
			} else if _, err := exec.LookPath(s.Command); err != nil {
				item.Reason = s.Command + " was not found on this server"
			}
			item.Protected = item.Reason == ""
			items = append(items, item)
			if item.Protected {
				units = append(units, backupUnit{source: s, target: s.Filename})
			}
		case "container":
			u, it := c.resolveContainer(ctx, s)
			units, items = append(units, u...), append(items, it...)
		case "machine":
			u, it := c.resolveMachine(ctx, s)
			units, items = append(units, u...), append(items, it...)
		default:
			items = append(items, agentprotocol.BackupItem{Source: s.Name, Kind: s.Kind, Reason: "This agent does not support this kind of source; upgrade it"})
		}
	}
	return units, items
}

func statErr(p string) error {
	_, err := os.Stat(p)
	return err
}

// readable explains why the agent cannot read p, or returns "".
func readable(p string) string {
	info, err := os.Stat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "Not found on this server. When the agent runs in a container, mount it into the container at the same path"
	case errors.Is(err, fs.ErrPermission):
		return "The agent may not read it"
	case err != nil:
		return err.Error()
	}
	if info.IsDir() {
		f, err := os.Open(p)
		if err != nil {
			return "The agent may not read it"
		}
		_, err = f.Readdirnames(1)
		f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return "The agent may not read it"
		}
	}
	return ""
}

// volumes lists the Docker volumes on this server.
func (c *Client) volumes(ctx context.Context) ([]dockerVolume, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://docker/volumes", nil)
	if err != nil {
		return nil, err
	}
	res, err := c.docker.Do(req)
	if err != nil {
		return nil, errors.New("Could not list Docker volumes: " + err.Error())
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("Could not list Docker volumes (HTTP %d)", res.StatusCode)
	}
	var list struct{ Volumes []dockerVolume }
	if err = json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&list); err != nil {
		return nil, errors.New("Invalid volume list from Docker")
	}
	sort.Slice(list.Volumes, func(i, j int) bool { return list.Volumes[i].Name < list.Volumes[j].Name })
	return list.Volumes, nil
}

func (c *Client) resticBinary() (string, error) {
	name := c.config.Restic
	if name == "" {
		name = "restic"
	}
	p, err := exec.LookPath(name)
	if err != nil && c.windows() {
		return c.fetchRestic(context.Background())
	}
	if err != nil {
		return "", errors.New("restic is not installed on this server. The agent image includes it; for other installs, install restic 0.17 or later")
	}
	return p, nil
}

// runBackup runs the hooks and the backups, writes progress to raw, and ends
// with the result line. Its own errors are part of the result.
func (c *Client) runBackup(ctx context.Context, spec agentprotocol.Backup, units []backupUnit, items []agentprotocol.BackupItem, raw io.Writer) error {
	secrets := []string{}
	for _, v := range spec.Env {
		secrets = append(secrets, v)
	}
	for _, d := range spec.Destinations {
		secrets = append(secrets, d.Password)
		for _, v := range d.Env {
			secrets = append(secrets, v)
		}
		for _, v := range d.Files {
			secrets = append(secrets, v)
		}
	}
	out := newRedactor(raw, secrets)
	result := agentprotocol.BackupResult{Items: items, Destinations: []agentprotocol.BackupDestinationResult{}, Hooks: []agentprotocol.BackupHookResult{}}
	fmt.Fprintf(out, "Backing up %s on %s.\n", spec.Name, spec.Host)
	skipped := 0
	for _, item := range items {
		switch {
		case item.Protected:
			fmt.Fprintf(out, "  protected  %s %s\n", item.Kind, item.Target)
		case item.Reason == leftOut:
			fmt.Fprintf(out, "  left out   %s %s\n", item.Kind, item.Target)
		case excused(item.Reason):
			fmt.Fprintf(out, "  left out   %s %s: %s\n", item.Kind, item.Target, item.Reason)
		default:
			skipped++
			fmt.Fprintf(out, "  skipped    %s %s: %s\n", item.Kind, item.Target, item.Reason)
		}
	}
	restic, err := c.resticBinary()
	stopped := false
	if err != nil {
		result.Error, stopped = err.Error(), true
	} else if len(units) == 0 {
		result.Error, stopped = "Nothing to back up: every source was skipped", true
	}
	for _, h := range spec.Hooks {
		if h.Phase != "pre" {
			continue
		}
		if stopped {
			result.Hooks = append(result.Hooks, agentprotocol.BackupHookResult{Name: h.Name, Phase: h.Phase, Status: "skipped"})
			continue
		}
		r := c.runHook(ctx, spec, h, "", out)
		result.Hooks = append(result.Hooks, r)
		if r.Status == "failed" && h.OnFailure != "continue" {
			stopped = true
			result.Error = "The pre hook " + h.Name + " failed, so nothing was backed up"
		}
	}
	if !stopped && ctx.Err() == nil {
		c.backupAll(ctx, restic, spec, units, out, &result)
	}
	switch {
	case ctx.Err() != nil:
		result.Status, result.Error = "failed", "The backup was canceled or timed out"
	case stopped:
		result.Status = "failed"
	default:
		succeeded := 0
		for _, d := range result.Destinations {
			if d.Status == "succeeded" {
				succeeded++
			}
		}
		switch {
		case succeeded == len(result.Destinations) && skipped == 0:
			result.Status = "succeeded"
		case succeeded == 0 && !slices.ContainsFunc(result.Destinations, func(d agentprotocol.BackupDestinationResult) bool { return d.Status == "partial" }):
			result.Status = "failed"
		default:
			result.Status = "partial"
		}
		if skipped > 0 && result.Error == "" {
			result.Error = fmt.Sprintf("%d of the policy's sources were skipped", skipped)
		}
	}
	// Post hooks clean up whatever happened, with the outcome so far.
	for _, h := range spec.Hooks {
		if h.Phase != "post" {
			continue
		}
		hookCtx := ctx
		if ctx.Err() != nil {
			// Cleanup still runs, for at most its own timeout.
			hookCtx = context.WithoutCancel(ctx)
		}
		r := c.runHook(hookCtx, spec, h, result.Status, out)
		result.Hooks = append(result.Hooks, r)
		if r.Status == "failed" && h.OnFailure != "continue" {
			result.Status = "failed"
			if result.Error == "" {
				result.Error = "The post hook " + h.Name + " failed"
			}
		}
	}
	out.Flush()
	result.Error = out.redact(result.Error)
	for i := range result.Destinations {
		d := &result.Destinations[i]
		d.Error = out.redact(d.Error)
		if d.Retention != nil {
			d.Retention.Error = out.redact(d.Retention.Error)
		}
		for j := range d.Snapshots {
			d.Snapshots[j].Error = out.redact(d.Snapshots[j].Error)
		}
	}
	for i := range result.Hooks {
		result.Hooks[i].Error = out.redact(result.Hooks[i].Error)
	}
	line, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(raw, "%s%s\n", agentprotocol.BackupResultMarker, line)
	return err
}

type readyDestination struct {
	index int
	dest  agentprotocol.BackupDestination
	env   []string
}

// backupAll checks every destination, then saves each unit to each ready
// destination in order. A destination's failure does not stop the others.
func (c *Client) backupAll(ctx context.Context, restic string, spec agentprotocol.Backup, units []backupUnit, out io.Writer, result *agentprotocol.BackupResult) {
	ready := []readyDestination{}
	for i, d := range spec.Destinations {
		r := agentprotocol.BackupDestinationResult{ID: d.ID, Name: d.Name, Snapshots: []agentprotocol.BackupSnapshot{}}
		env, cleanup, err := c.resticEnv(d)
		defer cleanup()
		fmt.Fprintf(out, "Opening repository %s.\n", d.Name)
		initialized := false
		// A local repository is written to: refuse read-only and missing
		// directories before restic tries.
		if p, m, local, _ := c.localRepository(d); err == nil && local {
			if reason := writable(d.Repository, p, m); reason != "" {
				err = errors.New(reason)
			}
		}
		if err == nil {
			initialized, err = ensureRepository(ctx, restic, env)
		}
		if err != nil {
			r.Status, r.Error = "failed", err.Error()
			fmt.Fprintf(out, "  %s: %v\n", d.Name, err)
		} else {
			r.Initialized = initialized
			if initialized {
				fmt.Fprintf(out, "  Initialized a new repository for %s.\n", d.Name)
			}
			ready = append(ready, readyDestination{i, d, env})
		}
		result.Destinations = append(result.Destinations, r)
	}
	for _, u := range units {
		if ctx.Err() != nil || len(ready) == 0 {
			break
		}
		var special []agentprotocol.BackupSnapshot
		switch {
		case u.container != nil && u.part == "data":
			special = c.backupContainer(ctx, restic, spec, &u, ready, out)
		case u.container != nil:
			special = c.backupImage(ctx, restic, spec, u, ready, out)
		case u.machine != nil:
			special = c.backupMachine(ctx, restic, spec, u, ready, out)
		}
		if special != nil {
			for i, s := range special {
				d := &result.Destinations[ready[i].index]
				d.Snapshots = append(d.Snapshots, s)
			}
			continue
		}
		if u.source.Kind == "command" {
			for i, s := range c.backupCommand(ctx, restic, spec, u, ready, out) {
				d := &result.Destinations[ready[i].index]
				d.Snapshots = append(d.Snapshots, s)
			}
			continue
		}
		for _, r := range ready {
			fmt.Fprintf(out, "Saving %s %s to %s.\n", u.source.Kind, u.target, r.dest.Name)
			args := append(snapshotArgs(spec, u), "--exclude-caches")
			args = append(args, c.shadowArgs(u.paths)...)
			for _, e := range spec.Excludes {
				args = append(args, "--exclude", e)
			}
			args = append(append(args, "--"), u.paths...)
			s := runRestic(ctx, restic, r.env, args, nil, out)
			s.Source, s.Target = u.source.Name, u.target
			d := &result.Destinations[r.index]
			d.Snapshots = append(d.Snapshots, s)
		}
	}
	for i := range result.Destinations {
		d := &result.Destinations[i]
		if d.Status != "" {
			continue
		}
		// Sources not attempted, after a cancellation, count as not saved.
		saved, complete := 0, 0
		for _, s := range d.Snapshots {
			if s.Status != "failed" {
				saved++
			}
			if s.Status == "saved" {
				complete++
			}
		}
		switch {
		case saved == 0:
			d.Status, d.Error = "failed", "No source was saved"
		case complete == len(units):
			d.Status = "succeeded"
		default:
			d.Status, d.Error = "partial", fmt.Sprintf("%d of %d sources were not saved completely", len(units)-complete, len(units))
		}
	}
	if spec.Retention != nil {
		for _, r := range ready {
			d := &result.Destinations[r.index]
			d.Retention = retain(ctx, restic, spec, r, d.Status, out)
		}
	}
}

// snapshotArgs are the backup arguments shared by every kind of source.
// The tags let restic's own CLI find a policy's snapshots.
func snapshotArgs(spec agentprotocol.Backup, u backupUnit) []string {
	args := []string{"backup", "--json", "--host", spec.Host, "--tag", "wmi:policy:" + spec.Policy, "--tag", "wmi:source:" + u.source.Name}
	if u.volume != "" {
		args = append(args, "--tag", "wmi:volume:"+u.volume)
	}
	if u.container != nil {
		args = append(args, "--tag", agentprotocol.TagContainer+u.container.Name)
	}
	if u.machine != nil {
		args = append(args, "--tag", agentprotocol.TagMachine+spec.Host)
	}
	if u.capture != "" {
		args = append(args, "--tag", agentprotocol.TagCapture+u.capture, "--tag", agentprotocol.TagPart+u.part)
	}
	if u.device != "" {
		args = append(args, "--tag", agentprotocol.TagDevice+u.device)
	}
	return args
}

// backupCommand streams one run of a command source into every ready
// destination at once, so each copy holds the same output. When the
// command fails, restic is stopped before its input ends, so no destination
// keeps a partial copy.
func (c *Client) backupCommand(ctx context.Context, restic string, spec agentprotocol.Backup, u backupUnit, ready []readyDestination, out io.Writer) []agentprotocol.BackupSnapshot {
	names := []string{}
	for _, r := range ready {
		names = append(names, r.dest.Name)
	}
	fmt.Fprintf(out, "Saving the output of %s as %s to %s.\n", u.source.Name, u.source.Filename, strings.Join(names, ", "))
	args := append(snapshotArgs(spec, u), "--stdin", "--stdin-filename", u.source.Filename)
	return c.streamSnapshots(ctx, restic, ready, args, u, out, func(ctx context.Context, w io.Writer) string {
		commandCtx := ctx
		if u.source.Timeout > 0 {
			var cancel context.CancelFunc
			commandCtx, cancel = context.WithTimeout(ctx, time.Duration(u.source.Timeout)*time.Second)
			defer cancel()
		}
		cmd := exec.CommandContext(commandCtx, u.source.Command, u.source.Args...)
		platform.IsolateCommand(cmd)
		cmd.Env = c.commandEnv(spec, "source", "")
		cmd.Stdout = w
		cmd.Stderr = out
		cmd.WaitDelay = 5 * time.Second
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case commandCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
			return fmt.Sprintf("The command did not finish within %ds; nothing was saved", u.source.Timeout)
		case errors.As(err, &exit):
			return fmt.Sprintf("The command exited with status %d; nothing was saved", exit.ExitCode())
		case err != nil:
			return "The command failed: " + err.Error()
		}
		return ""
	})
}

// streamSnapshots streams what produce writes into every ready destination
// at once (restic backup --stdin with args), so each copy holds the same
// data. When produce fails (returns why), restic is stopped before its
// input ends, so no destination keeps a partial copy.
func (c *Client) streamSnapshots(ctx context.Context, restic string, ready []readyDestination, args []string, u backupUnit, out io.Writer, produce func(ctx context.Context, w io.Writer) string) []agentprotocol.BackupSnapshot {
	snapshots := make([]agentprotocol.BackupSnapshot, len(ready))
	inputs := make([]io.Writer, len(ready))
	cancels := make([]context.CancelFunc, len(ready))
	closers := make([]*io.PipeWriter, len(ready))
	var wg sync.WaitGroup
	for i, r := range ready {
		resticCtx, cancel := context.WithCancel(ctx)
		cancels[i] = cancel
		pr, pw := io.Pipe()
		inputs[i], closers[i] = pw, pw
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A restic that stops reading must not block the producer.
			defer pr.CloseWithError(errors.New("restic stopped reading"))
			s := runRestic(resticCtx, restic, r.env, args, pr, out)
			s.Source, s.Target = u.source.Name, u.target
			snapshots[i] = s
		}()
	}
	failure := produce(ctx, &fanout{writers: inputs, failed: make([]bool, len(inputs))})
	if failure != "" {
		fmt.Fprintf(out, "  %s\n", failure)
		for _, cancel := range cancels {
			cancel()
		}
	}
	for _, w := range closers {
		if failure != "" {
			// restic never sees the end of its input, so it cannot save
			// what it has before it is stopped.
			w.CloseWithError(errors.New(failure))
		} else {
			w.Close()
		}
	}
	wg.Wait()
	for i := range snapshots {
		cancels[i]()
		if failure != "" {
			snapshots[i] = agentprotocol.BackupSnapshot{Source: u.source.Name, Target: u.target, Status: "failed", Error: failure}
		}
	}
	return snapshots
}

// fanout copies to every writer that still accepts data.
type fanout struct {
	writers []io.Writer
	failed  []bool
}

func (f *fanout) Write(p []byte) (int, error) {
	alive := 0
	for i, w := range f.writers {
		if f.failed[i] {
			continue
		}
		if _, err := w.Write(p); err != nil {
			f.failed[i] = true
			continue
		}
		alive++
	}
	if alive == 0 {
		return 0, errors.New("every repository stopped reading")
	}
	return len(p), nil
}

// baseEnv keeps only what programs need to run from the agent's environment,
// so nothing the agent was started with reaches restic or hooks by accident.
func baseEnv() []string {
	keep := []string{"PATH", "HOME", "USER", "LANG", "LC_ALL", "TZ", "TMPDIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy", "SystemRoot", "SYSTEMROOT", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "ComSpec", "PATHEXT"}
	env := []string{}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(keep, k) {
			env = append(env, kv)
		}
	}
	return env
}

// resticEnv carries the repository, its password and backend credentials;
// only restic receives it. A destination's files are written to a private
// directory, which cleanup removes.
func (c *Client) resticEnv(d agentprotocol.BackupDestination) (env []string, cleanup func(), err error) {
	cleanup = func() {}
	// Core checks a repository's variables too; the agent does not trust
	// it to: only the backend's own variables, and no rclone options that
	// run programs or touch files here.
	if err := backupenv.Check(d.Repository, d.Env); err != nil {
		return nil, cleanup, err
	}
	env = baseEnv()
	if c.config.Rclone != "" {
		// restic starts rclone from PATH.
		if p, err := exec.LookPath(c.config.Rclone); err == nil {
			for i, kv := range env {
				if strings.HasPrefix(kv, "PATH=") {
					env[i] = "PATH=" + filepath.Dir(p) + string(os.PathListSeparator) + strings.TrimPrefix(kv, "PATH=")
				}
			}
		}
	}
	repository, _, _, err := c.localRepository(d)
	if err != nil {
		return nil, cleanup, err
	}
	if d.LimitUpload > 0 {
		env = append(env, limitUpload+strconv.Itoa(d.LimitUpload))
	}
	if d.LimitDownload > 0 {
		env = append(env, limitDownload+strconv.Itoa(d.LimitDownload))
	}
	env = append(env, "RESTIC_REPOSITORY="+repository, "RESTIC_PASSWORD="+d.Password,
		"RESTIC_CACHE_DIR="+filepath.Join(filepath.Dir(c.config.StateFile), "restic-cache"), "RESTIC_PROGRESS_FPS=0.1")
	paths := map[string]string{}
	if len(d.Files) > 0 {
		dir, err := os.MkdirTemp(filepath.Dir(c.config.StateFile), "repository-")
		if err != nil {
			return nil, cleanup, fmt.Errorf("Could not write the repository's credentials: %w", err)
		}
		cleanup = func() { os.RemoveAll(dir) }
		for name, content := range d.Files {
			if name == "" || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
				cleanup()
				return nil, func() {}, errors.New("Invalid repository file name")
			}
			p := filepath.Join(dir, name)
			if err := os.WriteFile(p, []byte(content), 0600); err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("Could not write the repository's credentials: %w", err)
			}
			paths[name] = p
		}
	}
	keys := make([]string, 0, len(d.Env))
	for k := range d.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := d.Env[k]
		if name, ok := strings.CutPrefix(v, "${file:"); ok && strings.HasSuffix(name, "}") {
			p, found := paths[strings.TrimSuffix(name, "}")]
			if !found {
				cleanup()
				return nil, func() {}, fmt.Errorf("The repository's %s file is missing", strings.TrimSuffix(name, "}"))
			}
			v = p
		}
		env = append(env, k+"="+v)
	}
	return env, cleanup, nil
}

// commandEnv is for hooks and command sources: the policy's variables and
// no repository secrets.
func (c *Client) commandEnv(spec agentprotocol.Backup, phase, status string) []string {
	env := baseEnv()
	for k, v := range spec.Env {
		env = append(env, k+"="+v)
	}
	env = append(env, "WMI_BACKUP_POLICY="+spec.Name, "WMI_BACKUP_PHASE="+phase)
	if status != "" {
		env = append(env, "WMI_BACKUP_STATUS="+status)
	}
	return env
}

// ensureRepository opens the repository, creating it when nothing is
// there yet. It reports whether it created one.
func ensureRepository(ctx context.Context, restic string, env []string) (bool, error) {
	run := func(args ...string) (int, string, error) {
		cmd := exec.CommandContext(ctx, restic, args...)
		platform.IsolateCommand(cmd)
		cmd.Env = env
		limitRestic(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.WaitDelay = 5 * time.Second
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), lastLine(stderr.String()), nil
		}
		return 0, lastLine(stderr.String()), err
	}
	code, message, err := run("cat", "config", "--quiet")
	switch {
	case err != nil:
		return false, err
	case code == 0:
		return false, nil
	case code == 12:
		return false, errors.New("The repository password is wrong")
	case code == 10:
		code, message, err = run("init", "--quiet")
		if err == nil && code != 0 {
			err = fmt.Errorf("Could not create the repository: %s", message)
		}
		return err == nil, err
	}
	if message == "" {
		message = fmt.Sprintf("restic exited with status %d", code)
	}
	return false, errors.New("Could not open the repository: " + message)
}

// checkDestinations opens each destination without creating or changing
// anything.
func (c *Client) checkDestinations(ctx context.Context, spec agentprotocol.Backup) []agentprotocol.BackupCheck {
	out := []agentprotocol.BackupCheck{}
	restic, err := c.resticBinary()
	for _, d := range spec.Destinations {
		check := agentprotocol.BackupCheck{ID: d.ID, Name: d.Name, State: "unreachable"}
		if err != nil {
			check.Message = err.Error()
			out = append(out, check)
			continue
		}
		env, cleanup, envErr := c.resticEnv(d)
		if envErr != nil {
			check.Message = envErr.Error()
			out = append(out, check)
			continue
		}
		check.State, check.Message = checkRepository(ctx, restic, env)
		cleanup()
		secrets := []string{d.Password}
		for _, v := range d.Env {
			secrets = append(secrets, v)
		}
		for _, v := range d.Files {
			secrets = append(secrets, v)
		}
		check.Message = newRedactor(io.Discard, secrets).redact(check.Message)
		out = append(out, check)
	}
	return out
}

// listSnapshots lists each destination's snapshots without locking.
func (c *Client) listSnapshots(ctx context.Context, spec agentprotocol.Backup) []agentprotocol.BackupSnapshotList {
	out := []agentprotocol.BackupSnapshotList{}
	restic, err := c.resticBinary()
	for _, d := range spec.Destinations {
		list := agentprotocol.BackupSnapshotList{ID: d.ID, Name: d.Name, Snapshots: []agentprotocol.BackupSnapshotInfo{}}
		if err != nil {
			list.Error = err.Error()
			out = append(out, list)
			continue
		}
		env, cleanup, envErr := c.resticEnv(d)
		if envErr != nil {
			list.Error = envErr.Error()
			out = append(out, list)
			continue
		}
		list.Snapshots, list.Error = resticSnapshots(ctx, restic, env)
		cleanup()
		secrets := []string{d.Password}
		for _, v := range d.Env {
			secrets = append(secrets, v)
		}
		list.Error = newRedactor(io.Discard, secrets).redact(list.Error)
		out = append(out, list)
	}
	return out
}

// measure reports each destination's stored size.
func (c *Client) measure(ctx context.Context, spec agentprotocol.Backup) []agentprotocol.BackupStats {
	out := []agentprotocol.BackupStats{}
	restic, err := c.resticBinary()
	for _, d := range spec.Destinations {
		stats := agentprotocol.BackupStats{ID: d.ID, Name: d.Name}
		if err != nil {
			stats.Error = err.Error()
			out = append(out, stats)
			continue
		}
		env, cleanup, envErr := c.resticEnv(d)
		if envErr != nil {
			stats.Error = envErr.Error()
			out = append(out, stats)
			continue
		}
		var stdout, stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, restic, "stats", "--json", "--mode", "raw-data", "--no-lock")
		platform.IsolateCommand(cmd)
		cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, &stdout, &stderr, 5*time.Second
		limitRestic(cmd)
		runErr := cmd.Run()
		cleanup()
		var raw struct {
			Size         int64 `json:"total_size"`
			Uncompressed int64 `json:"total_uncompressed_size"`
			Snapshots    int   `json:"snapshots_count"`
		}
		switch {
		case runErr != nil:
			stats.Error = lastLine(stderr.String())
			if stats.Error == "" {
				stats.Error = runErr.Error()
			}
		case json.Unmarshal(stdout.Bytes(), &raw) != nil:
			stats.Error = "restic reported the size in a form the agent does not read"
		default:
			stats.Bytes, stats.Uncompressed, stats.Snapshots = raw.Size, raw.Uncompressed, raw.Snapshots
		}
		secrets := []string{d.Password}
		for _, v := range d.Env {
			secrets = append(secrets, v)
		}
		stats.Error = newRedactor(io.Discard, secrets).redact(stats.Error)
		out = append(out, stats)
	}
	return out
}

// resticSnapshots runs restic snapshots --json.
func resticSnapshots(ctx context.Context, restic string, env []string) ([]agentprotocol.BackupSnapshotInfo, string) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, restic, "snapshots", "--json", "--no-lock")
	platform.IsolateCommand(cmd)
	cmd.Env = env
	limitRestic(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		message := lastLine(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return []agentprotocol.BackupSnapshotInfo{}, message
	}
	var raw []struct {
		ID       string   `json:"id"`
		Time     string   `json:"time"`
		Hostname string   `json:"hostname"`
		Paths    []string `json:"paths"`
		Tags     []string `json:"tags"`
		Summary  *struct {
			Bytes int64 `json:"total_bytes_processed"`
			Files int64 `json:"total_files_processed"`
			Added int64 `json:"data_added"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &raw); err != nil {
		return []agentprotocol.BackupSnapshotInfo{}, "restic listed snapshots in a form the agent does not read"
	}
	out := make([]agentprotocol.BackupSnapshotInfo, 0, len(raw))
	for _, s := range raw {
		info := agentprotocol.BackupSnapshotInfo{ID: s.ID, Time: s.Time, Host: s.Hostname, Paths: s.Paths, Tags: s.Tags}
		if info.Paths == nil {
			info.Paths = []string{}
		}
		if info.Tags == nil {
			info.Tags = []string{}
		}
		if s.Summary != nil {
			info.Bytes, info.Files, info.Added = s.Summary.Bytes, s.Summary.Files, s.Summary.Added
		}
		out = append(out, info)
	}
	return out, ""
}

// checkRepository opens a repository with its password: ready,
// uninitialized, wrong-password or unreachable.
func checkRepository(ctx context.Context, restic string, env []string) (string, string) {
	// restic retries unreachable backends for minutes; a test answers sooner.
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, restic, "cat", "config", "--quiet", "--no-lock")
	platform.IsolateCommand(cmd)
	cmd.Env = env
	limitRestic(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return "ready", ""
	case errors.As(err, &exit) && exit.ExitCode() == 10:
		return "uninitialized", "Nothing is there yet; the first backup creates the repository"
	case errors.As(err, &exit) && exit.ExitCode() == 12:
		return "wrong-password", "A repository is there and the password does not open it"
	}
	message := lastLine(stderr.String())
	if ctx.Err() != nil {
		message = fmt.Sprintf("No answer within %s", checkTimeout) + map[bool]string{true: "", false: ": " + message}[message == ""]
	} else if message == "" {
		message = err.Error()
	}
	return "unreachable", message
}

// checkTimeout bounds a repository check.
var checkTimeout = 30 * time.Second

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "Fatal: ")
}

// runRestic runs restic backup with JSON output and reports its snapshot.
// Progress is written to out at most every 30 seconds.
func runRestic(ctx context.Context, restic string, env, args []string, stdin io.Reader, out io.Writer) agentprotocol.BackupSnapshot {
	s := agentprotocol.BackupSnapshot{Status: "failed"}
	cmd := exec.CommandContext(ctx, restic, args...)
	platform.IsolateCommand(cmd)
	cmd.Env = env
	limitRestic(cmd)
	cmd.WaitDelay = 10 * time.Second
	var input io.WriteCloser
	var err error
	if stdin != nil {
		if input, err = cmd.StdinPipe(); err != nil {
			s.Error = err.Error()
			return s
		}
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		s.Error = err.Error()
		return s
	}
	var stderr tail
	cmd.Stderr = io.MultiWriter(&stderr, out)
	if err = cmd.Start(); err != nil {
		s.Error = "Could not start restic: " + err.Error()
		return s
	}
	if input != nil {
		// Only a complete input ends restic's: after a read error input
		// stays open until restic is stopped, and Wait closes it.
		go func() {
			if _, err := io.Copy(input, stdin); err == nil {
				input.Close()
			}
		}()
	}
	var summary struct {
		SnapshotID     string  `json:"snapshot_id"`
		FilesNew       int     `json:"files_new"`
		FilesChanged   int     `json:"files_changed"`
		Files          int     `json:"total_files_processed"`
		DataAdded      int64   `json:"data_added"`
		BytesProcessed int64   `json:"total_bytes_processed"`
		Duration       float64 `json:"total_duration"`
	}
	lastProgress := time.Now()
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		var message struct {
			Type       string  `json:"message_type"`
			Percent    float64 `json:"percent_done"`
			Bytes      int64   `json:"bytes_done"`
			TotalBytes int64   `json:"total_bytes"`
			Files      int     `json:"files_done"`
			Item       string  `json:"item"`
			Error      struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &message) != nil {
			fmt.Fprintf(out, "%s\n", line)
			continue
		}
		switch message.Type {
		case "status":
			if time.Since(lastProgress) >= 30*time.Second {
				lastProgress = time.Now()
				fmt.Fprintf(out, "  %.0f%%: %s of %s, %d files\n", message.Percent*100, size(message.Bytes), size(message.TotalBytes), message.Files)
			}
		case "error":
			fmt.Fprintf(out, "  could not read %s: %s\n", message.Item, message.Error.Message)
		case "summary":
			_ = json.Unmarshal(line, &summary)
		}
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	code := 0
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		code = -1
	}
	s.ID, s.FilesNew, s.FilesChanged, s.Files = summary.SnapshotID, summary.FilesNew, summary.FilesChanged, summary.Files
	s.BytesAdded, s.Bytes, s.Seconds = summary.DataAdded, summary.BytesProcessed, summary.Duration
	switch {
	case ctx.Err() != nil:
		s.Status, s.Error = "failed", "Stopped before the snapshot was saved"
	case code == 0 && s.ID != "":
		s.Status = "saved"
	case code == 3 && s.ID != "":
		s.Status, s.Error = "incomplete", "Some files could not be read; the snapshot holds the rest"
	default:
		s.Status, s.Error = "failed", lastLine(stderr.String())
		if s.Error == "" {
			s.Error = fmt.Sprintf("restic exited with status %d", code)
		}
	}
	if s.Status == "saved" && slices.Contains(args, "--use-fs-snapshot") && strings.Contains(stderr.String(), noShadow) {
		s.Status, s.Error = "incomplete", "Windows made no shadow copy, so files that programs hold open may be missing or half written"
	}
	if s.ID != "" {
		fmt.Fprintf(out, "  Snapshot %s: %d new and %d changed of %d files, %s added of %s, %.1fs.\n", s.ID[:min(8, len(s.ID))], s.FilesNew, s.FilesChanged, s.Files, size(s.BytesAdded), size(s.Bytes), s.Seconds)
	}
	if s.Status == "failed" {
		fmt.Fprintf(out, "  Not saved: %s\n", s.Error)
	}
	return s
}

// tail keeps the end of a stream for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8<<10 {
		t.buf = t.buf[len(t.buf)-4<<10:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// runHook runs a pre or post hook with the policy's variables.
func (c *Client) runHook(ctx context.Context, spec agentprotocol.Backup, h agentprotocol.BackupHook, status string, out io.Writer) agentprotocol.BackupHookResult {
	r := agentprotocol.BackupHookResult{Name: h.Name, Phase: h.Phase, Status: "succeeded"}
	fmt.Fprintf(out, "Running the %s hook %s.\n", h.Phase, h.Name)
	if !c.config.BackupCommands {
		r.Status, r.Error = "failed", "Hooks are not enabled on this server. Restart the agent with -backup-commands"
		fmt.Fprintf(out, "  %s\n", r.Error)
		return r
	}
	timeout := time.Duration(h.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	hookCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(hookCtx, h.Command, h.Args...)
	platform.IsolateCommand(cmd)
	cmd.Env = c.commandEnv(spec, h.Phase, status)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	started := time.Now()
	err := cmd.Run()
	r.Seconds = time.Since(started).Seconds()
	var exit *exec.ExitError
	switch {
	case hookCtx.Err() == context.DeadlineExceeded:
		r.Status, r.Error, r.ExitCode = "failed", fmt.Sprintf("Did not finish within %s", timeout), -1
	case errors.As(err, &exit):
		r.Status, r.Error, r.ExitCode = "failed", fmt.Sprintf("Exited with status %d", exit.ExitCode()), exit.ExitCode()
	case err != nil:
		r.Status, r.Error, r.ExitCode = "failed", err.Error(), -1
	}
	if r.Status == "failed" {
		action := "the backup stops"
		switch {
		case h.OnFailure == "continue":
			action = "continuing"
		case h.Phase == "post":
			action = "the run fails"
		}
		fmt.Fprintf(out, "  The %s hook %s failed: %s; %s.\n", h.Phase, h.Name, r.Error, action)
	}
	return r
}

// redactor replaces secret values in output, a line at a time so a value
// split across writes is still found.
type redactor struct {
	mu      sync.Mutex
	w       io.Writer
	secrets []string
	buf     []byte
}

func newRedactor(w io.Writer, secrets []string) *redactor {
	kept := []string{}
	for _, s := range secrets {
		if len(s) >= 4 && !slices.Contains(kept, s) {
			kept = append(kept, s)
			// Values can also appear URL-escaped, as in repository URLs.
			if e := url.QueryEscape(s); e != s {
				kept = append(kept, e)
			}
		}
	}
	sort.Slice(kept, func(i, j int) bool { return len(kept[i]) > len(kept[j]) })
	return &redactor{w: w, secrets: kept}
}

func (r *redactor) redact(s string) string {
	for _, secret := range r.secrets {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	return s
}

func (r *redactor) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	for {
		i := bytes.IndexByte(r.buf, '\n')
		if i < 0 {
			break
		}
		if _, err := io.WriteString(r.w, r.redact(string(r.buf[:i+1]))); err != nil {
			return len(p), err
		}
		r.buf = r.buf[i+1:]
	}
	if len(r.buf) > 64<<10 {
		_, err := io.WriteString(r.w, r.redact(string(r.buf)))
		r.buf = nil
		return len(p), err
	}
	return len(p), nil
}

func (r *redactor) Flush() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) > 0 {
		_, _ = io.WriteString(r.w, r.redact(string(r.buf))+"\n")
		r.buf = nil
	}
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// The repository's bandwidth limits travel with its environment and become
// restic's flags.
const (
	limitUpload   = "WMI_RESTIC_LIMIT_UPLOAD="
	limitDownload = "WMI_RESTIC_LIMIT_DOWNLOAD="
)

// limitRestic adds the bandwidth limits in a restic command's environment
// to its flags.
func limitRestic(cmd *exec.Cmd) {
	flags := []string{}
	for _, kv := range cmd.Env {
		if v, ok := strings.CutPrefix(kv, limitUpload); ok {
			flags = append(flags, "--limit-upload", v)
		}
		if v, ok := strings.CutPrefix(kv, limitDownload); ok {
			flags = append(flags, "--limit-download", v)
		}
	}
	if len(flags) > 0 && len(cmd.Args) > 0 {
		cmd.Args = append(append([]string{cmd.Args[0]}, flags...), cmd.Args[1:]...)
	}
}
