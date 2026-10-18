package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

var (
	containerNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	suffixPattern        = regexp.MustCompile(`^[a-z0-9]{4,16}$`)
)

// resticDump writes one file of a snapshot to w (restic dump).
func resticDump(ctx context.Context, restic string, env []string, snapshot, p string, w io.Writer) error {
	cmd := exec.CommandContext(ctx, restic, "dump", "--no-lock", snapshot, p)
	platform.IsolateCommand(cmd)
	var stderr tail
	cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = env, w, &stderr, 10*time.Second
	limitRestic(cmd)
	if err := cmd.Run(); err != nil {
		return errors.New(failure(stderr.String(), err))
	}
	return nil
}

// readManifest reads a capture's JSON manifest from its snapshot.
func readManifest(ctx context.Context, restic string, env []string, snapshot, p string, into any) error {
	var buf bytes.Buffer
	if err := resticDump(ctx, restic, env, snapshot, p, &limitWriter{w: &buf, n: 32 << 20}); err != nil {
		return fmt.Errorf("Could not read the manifest %s from snapshot %s: %v", p, snapshot, err)
	}
	if json.Unmarshal(buf.Bytes(), into) != nil {
		return fmt.Errorf("The manifest %s in snapshot %s is not valid", p, snapshot)
	}
	return nil
}

type limitWriter struct {
	w io.Writer
	n int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errors.New("too large")
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// snapshotSizes counts the files and bytes of a snapshot below each of
// prefixes (restic ls).
func snapshotSizes(ctx context.Context, restic string, env []string, snapshot string, prefixes []string) map[string][2]int64 {
	sizes := map[string][2]int64{}
	if len(prefixes) == 0 {
		return sizes
	}
	cmd := exec.CommandContext(ctx, restic, "ls", "--no-lock", "--json", snapshot)
	platform.IsolateCommand(cmd)
	cmd.Env, cmd.WaitDelay = env, 10*time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return sizes
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		var n struct {
			Type, Path string
			Size       int64
		}
		if json.Unmarshal(scanner.Bytes(), &n) != nil || n.Type != "file" {
			continue
		}
		for _, p := range prefixes {
			if _, ok := under(n.Path, p); ok {
				s := sizes[p]
				sizes[p] = [2]int64{s[0] + 1, s[1] + n.Size}
			}
		}
	}
	_ = cmd.Wait()
	return sizes
}

// emptyOrMissing explains why a directory restored into is not usable.
func emptyOrMissing(host, p string, m *BackupMount) string {
	if reason := writable(host, p, m); reason != "" {
		return reason
	}
	if entries, err := os.ReadDir(p); err == nil && len(entries) > 0 {
		return host + " is not empty"
	}
	return ""
}

// containerRestorer carries one container restore.
type containerRestorer struct {
	c        *Client
	r        *agentprotocol.BackupContainerRestore
	d        agentprotocol.BackupDestination
	restic   string
	env      []string
	manifest agentprotocol.ContainerManifest
	inspect  map[string]any
	out      *redactor
	res      *agentprotocol.BackupContainerRestoreResult
	plan     *agentprotocol.ContainerRestorePlan
	// createRef is the image the container is created from; tempDir holds
	// a test's bind data; volumes maps original volume names to new ones.
	createRef string
	tempDir   string
	volumes   map[string]string
	binds     map[string]string
	original  *containerInspect
}

func (c *Client) containerRestore(ctx context.Context, spec agentprotocol.Backup, raw io.Writer) error {
	if len(spec.Destinations) != 1 || spec.ContainerRestore == nil {
		return errors.New("Invalid container restore")
	}
	r, d := spec.ContainerRestore, spec.Destinations[0]
	out := newRedactor(raw, destinationSecrets(d))
	res := &agentprotocol.BackupContainerRestoreResult{Status: "failed", Steps: []string{}, Created: []string{}}
	start := time.Now()
	cr := &containerRestorer{c: c, r: r, d: d, out: out, res: res, volumes: map[string]string{}, binds: map[string]string{}}
	finish := func(msg string) error {
		if cr.tempDir != "" {
			_ = filepath.WalkDir(cr.tempDir, func(p string, _ fs.DirEntry, _ error) error { _ = os.Chmod(p, 0o700); return nil })
			_ = os.RemoveAll(cr.tempDir)
		}
		if msg != "" {
			res.Status, res.Error = "failed", msg
			fmt.Fprintf(out, "Not restored: %s\n", msg)
		}
		res.Plan = cr.plan
		res.Seconds = time.Since(start).Seconds()
		out.Flush()
		res.Error = out.redact(res.Error)
		return resultLine(raw, res)
	}
	switch {
	case !snapshotPattern.MatchString(r.Snapshot) || r.Snapshot == "latest":
		return finish("Choose the container's snapshot by its ID")
	case r.ImageSnapshot != "" && (!snapshotPattern.MatchString(r.ImageSnapshot) || r.ImageSnapshot == "latest"):
		return finish("Choose the image's snapshot by its ID")
	case !strings.HasPrefix(r.Manifest, "/") || path.Clean(r.Manifest) != r.Manifest:
		return finish("Name the manifest's path in the snapshot")
	case r.Name != "" && !containerNamePattern.MatchString(r.Name):
		return finish("Use a container name of letters, digits, _, . and -")
	case !r.Test && r.Mode != "alongside" && r.Mode != "replace":
		return finish("Restore the container alongside the original or replace it")
	case !suffixPattern.MatchString(r.Suffix):
		return finish("Invalid restore suffix")
	case r.BindRoot != "" && !hostAbsolute(r.BindRoot):
		return finish("Restore bind mounts' data into an absolute directory")
	}
	var err error
	if cr.restic, err = c.resticBinary(); err != nil {
		return finish(err.Error())
	}
	env, cleanup, err := c.resticEnv(d)
	defer cleanup()
	if err != nil {
		return finish(err.Error())
	}
	cr.env = env
	if err = readManifest(ctx, cr.restic, env, r.Snapshot, r.Manifest, &cr.manifest); err != nil {
		return finish(err.Error())
	}
	if json.Unmarshal(cr.manifest.Inspect, &cr.inspect) != nil {
		return finish("The manifest has no container configuration")
	}
	if r.Test {
		cr.tempDir, err = os.MkdirTemp(filepath.Dir(c.config.StateFile), "container-test-")
		if err != nil {
			return finish("Could not make a temporary directory: " + err.Error())
		}
	}
	verb := "Planning"
	if !r.DryRun {
		verb = "Restoring"
	}
	fmt.Fprintf(out, "%s container %s from snapshot %s of %s (captured %s).\n", verb, cr.manifest.Name, shortID(r.Snapshot), d.Name, cr.manifest.CapturedAt)
	cr.plan = cr.makePlan(ctx)
	for _, w := range cr.plan.Warnings {
		fmt.Fprintf(out, "  Note: %s\n", w)
	}
	for _, conflict := range cr.plan.Conflicts {
		fmt.Fprintf(out, "  Conflict: %s\n", conflict)
	}
	if r.DryRun {
		res.Status = "planned"
		fmt.Fprintf(out, "Would restore %d files, %s, as %s.\n", cr.plan.Files, size(cr.plan.Bytes), cr.plan.Name)
		return finish("")
	}
	if len(cr.plan.Conflicts) > 0 {
		return finish(fmt.Sprintf("%d conflicts: %s", len(cr.plan.Conflicts), cr.plan.Conflicts[0]))
	}
	if err = cr.execute(ctx); err != nil {
		if r.Test {
			cr.removeTest()
		}
		return finish(err.Error())
	}
	if r.Test {
		status, msg := cr.watch(ctx)
		cr.removeTest()
		res.Status = status
		if status == "failed" {
			return finish(msg)
		}
		fmt.Fprintf(out, "Restore test passed: %s\n", msg)
		return finish("")
	}
	res.Status = "restored"
	fmt.Fprintf(out, "Restored container %s.\n", cr.plan.Name)
	return finish("")
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (cr *containerRestorer) step(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	cr.res.Steps = append(cr.res.Steps, s)
	fmt.Fprintf(cr.out, "%s\n", s)
}

// makePlan works out what the restore does on this server and what stands
// in its way, changing nothing.
func (cr *containerRestorer) makePlan(ctx context.Context) *agentprotocol.ContainerRestorePlan {
	c, r, m := cr.c, cr.r, cr.manifest
	p := &agentprotocol.ContainerRestorePlan{Mode: r.Mode, Volumes: []agentprotocol.ContainerPlanVolume{}, Binds: []agentprotocol.ContainerPlanBind{}, Networks: []agentprotocol.ContainerPlanNetwork{}, Ports: []string{}, Conflicts: []string{}, Warnings: []string{}}
	conflict := func(format string, args ...any) { p.Conflicts = append(p.Conflicts, fmt.Sprintf(format, args...)) }
	warn := func(format string, args ...any) { p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...)) }
	p.Name = r.Name
	if p.Name == "" {
		p.Name = m.Name
	}
	if r.Test {
		p.Mode, p.Name = "test", "wmi-restore-test-"+r.Suffix
	}
	// The name: free alongside, the original's when replacing.
	existing, err := c.inspectContainer(ctx, p.Name)
	switch {
	case err != nil && !strings.HasPrefix(err.Error(), "No container named"):
		conflict("Docker cannot be asked about containers: %v", err)
	case p.Mode == "replace" && existing == nil:
		conflict("There is no container named %s on this server to replace; restore it alongside instead", p.Name)
	case p.Mode == "replace":
		cr.original = existing
		p.Replaces = p.Name + "-replaced-" + time.Now().UTC().Format("20060102150405")
	case existing != nil:
		conflict("A container named %s already exists on this server; choose another name, or replace it", p.Name)
	}
	// The image.
	ref := m.Image
	p.Image.Ref = ref
	switch {
	case m.ImageID != "" && c.dockerJSON(ctx, "GET", "/images/"+url.PathEscape(m.ImageID)+"/json", nil, nil) == nil:
		p.Image.Action, cr.createRef = "present", m.ImageID
	case r.ImageSnapshot != "" && m.ImageFile != "":
		p.Image.Action, cr.createRef = "load", m.ImageID
		if cr.createRef == "" {
			cr.createRef = ref
		}
	case len(m.RepoDigests) > 0:
		p.Image.Action, p.Image.Pull = "pull", m.RepoDigests[0]
		cr.createRef = m.RepoDigests[0]
	default:
		p.Image.Action, p.Image.Pull, cr.createRef = "pull", ref, ref
		warn("The image was built locally or has no registry digest, and was not saved with the backup: %s is pulled as it is now, which may not be the version backed up", ref)
	}
	var info struct{ Architecture string }
	if m.Architecture != "" && c.dockerJSON(ctx, "GET", "/info", nil, &info) == nil && dockerArch(info.Architecture) != m.Architecture {
		warn("The image is for %s and this server is %s", m.Architecture, dockerArch(info.Architecture))
	}
	// Data: new volumes, and bind data under a directory of the operator's.
	prefixes := []string{}
	for _, mt := range m.Mounts {
		if mt.Data {
			prefixes = append(prefixes, mt.SnapshotPath)
		}
	}
	sizes := snapshotSizes(ctx, cr.restic, cr.env, r.Snapshot, prefixes)
	for _, mt := range m.Mounts {
		files, bytes := sizes[mt.SnapshotPath][0], sizes[mt.SnapshotPath][1]
		switch {
		case mt.Type == "volume" && mt.Data:
			name := mt.Name + "-restored-" + r.Suffix
			if r.Test {
				name = "wmi-restore-test-" + r.Suffix + "-" + shortID(mt.Name)
			}
			cr.volumes[mt.Name] = name
			if c.dockerJSON(ctx, "GET", "/volumes/"+url.PathEscape(name), nil, nil) == nil {
				conflict("The volume %s already exists", name)
			}
			p.Volumes = append(p.Volumes, agentprotocol.ContainerPlanVolume{Original: mt.Name, Name: name, Destination: mt.Destination, Files: files, Bytes: bytes})
		case mt.Type == "bind" && mt.Data:
			b := agentprotocol.ContainerPlanBind{Source: mt.Source, Destination: mt.Destination, Action: "restore", Files: files, Bytes: bytes}
			switch {
			case r.Test:
				b.Target = filepath.Join(cr.tempDir, filepath.FromSlash(strings.TrimPrefix(treePath(mt.Source), "/")))
			case r.BindRoot == "":
				conflict("Choose a directory to restore the bind mount %s into; original bind paths are never overwritten", mt.Source)
			default:
				b.Target = strings.TrimRight(r.BindRoot, `/\`) + treePath(mt.Source)
				if seen, mnt, err := c.translate(b.Target); err != nil {
					conflict("%s: %v", b.Target, err)
				} else if reason := emptyOrMissing(b.Target, seen, mnt); reason != "" {
					conflict("Cannot restore the bind mount %s into %s: %s", mt.Source, b.Target, reason)
				}
			}
			cr.binds[mt.Source] = b.Target
			p.Binds = append(p.Binds, b)
		case mt.Type == "bind":
			p.Binds = append(p.Binds, agentprotocol.ContainerPlanBind{Source: mt.Source, Destination: mt.Destination, Target: mt.Source, Action: "keep"})
			if seen, _, err := c.translate(mt.Source); err == nil && statErr(seen) != nil && !r.Test {
				conflict("%s, mounted at %s, does not exist on this server", mt.Source, mt.Destination)
			}
		case mt.Type == "volume":
			warn("The volume %s (driver %s) was not backed up; it is mounted as it is", mt.Name, mt.Driver)
		}
		p.Files += files
		p.Bytes += bytes
	}
	// Networks and ports.
	if !r.Test {
		for _, n := range m.Networks {
			if n == "bridge" || n == "host" || n == "none" {
				continue
			}
			action := "join"
			if c.dockerJSON(ctx, "GET", "/networks/"+url.PathEscape(n), nil, nil) != nil {
				action = "create"
			}
			p.Networks = append(p.Networks, agentprotocol.ContainerPlanNetwork{Name: n, Action: action})
		}
	}
	hostConfig, _ := cr.inspect["HostConfig"].(map[string]any)
	bindings, _ := hostConfig["PortBindings"].(map[string]any)
	if !r.Test && !r.DropPorts && len(bindings) > 0 {
		used := cr.usedPorts(ctx)
		keys := slices.Sorted(mapsKeys(bindings))
		for _, port := range keys {
			list, _ := bindings[port].([]any)
			for _, b := range list {
				hb, _ := b.(map[string]any)
				hp, _ := hb["HostPort"].(string)
				if hp == "" {
					continue
				}
				p.Ports = append(p.Ports, hp+" → "+port)
				if owner, ok := used[hp]; ok && (p.Mode != "replace" || cr.original == nil || owner != cr.original.Name) {
					conflict("Port %s is in use by %s; drop the published ports or stop it", hp, owner)
				}
			}
		}
	}
	if links, _ := hostConfig["Links"].([]any); len(links) > 0 {
		warn("Legacy links are not restored")
	}
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(append(b, []byte("\n"+r.Snapshot+"\n"+r.ImageSnapshot)...))
	p.Digest = hex.EncodeToString(sum[:])
	return p
}

func mapsKeys(m map[string]any) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// dockerArch maps Docker's /info architecture to an image's.
func dockerArch(a string) string {
	switch a {
	case "x86_64":
		return "amd64"
	case "aarch64":
		return "arm64"
	case "armv7l":
		return "arm"
	}
	return a
}

// usedPorts maps each host port published by a running container to it.
func (cr *containerRestorer) usedPorts(ctx context.Context) map[string]string {
	var list []struct {
		Names []string
		Ports []struct{ PublicPort int }
	}
	used := map[string]string{}
	if cr.c.dockerJSON(ctx, "GET", "/containers/json", nil, &list) != nil {
		return used
	}
	for _, ct := range list {
		name := ""
		if len(ct.Names) > 0 {
			name = strings.TrimPrefix(ct.Names[0], "/")
		}
		for _, p := range ct.Ports {
			if p.PublicPort > 0 {
				used[fmt.Sprint(p.PublicPort)] = name
			}
		}
	}
	return used
}

// execute carries out the plan. Replacing, a failure after the original
// was renamed gives it its name back and starts it again.
func (cr *containerRestorer) execute(ctx context.Context) (err error) {
	c, r, p, m := cr.c, cr.r, cr.plan, cr.manifest
	// The image.
	switch p.Image.Action {
	case "load":
		cr.step("Loading the image %s from snapshot %s.", m.Image, shortID(r.ImageSnapshot))
		if err := cr.loadImage(ctx); err != nil {
			return err
		}
	case "pull":
		cr.step("Pulling %s.", p.Image.Pull)
		if err := cr.pull(ctx, p.Image.Pull); err != nil {
			return err
		}
	}
	// Volumes and bind data.
	for _, v := range p.Volumes {
		cr.step("Creating the volume %s and restoring %s into it.", v.Name, v.Original)
		driver := "local"
		for _, mt := range m.Mounts {
			if mt.Name == v.Original && mt.Driver != "" {
				driver = mt.Driver
			}
		}
		if err := c.dockerJSON(ctx, "POST", "/volumes/create", map[string]any{"Name": v.Name, "Driver": driver, "Labels": map[string]string{"wemanageit.restored-from": r.Snapshot}}, nil); err != nil {
			return fmt.Errorf("Could not create the volume %s: %v", v.Name, err)
		}
		cr.res.Created = append(cr.res.Created, "volume "+v.Name)
		var vol struct{ Mountpoint string }
		if err := c.dockerJSON(ctx, "GET", "/volumes/"+url.PathEscape(v.Name), nil, &vol); err != nil || vol.Mountpoint == "" {
			return fmt.Errorf("Docker reports no data directory for the volume %s", v.Name)
		}
		seen, mnt, err := c.translate(vol.Mountpoint)
		if err != nil {
			return err
		}
		if reason := writable(vol.Mountpoint, seen, mnt); reason != "" {
			return errors.New(reason)
		}
		if err := cr.restorePath(ctx, snapshotPathOf(m, v.Original, ""), seen, vol.Mountpoint); err != nil {
			return err
		}
	}
	for _, b := range p.Binds {
		if b.Action != "restore" {
			continue
		}
		cr.step("Restoring the bind mount %s into %s.", b.Source, b.Target)
		seen, _, err := c.translate(b.Target)
		if err != nil {
			return err
		}
		if err := cr.restorePath(ctx, snapshotPathOf(m, "", b.Source), seen, b.Target); err != nil {
			return err
		}
		if !r.Test {
			cr.res.Created = append(cr.res.Created, "directory "+b.Target)
		}
	}
	for _, n := range p.Networks {
		if n.Action == "create" {
			cr.step("Creating the network %s.", n.Name)
			if err := c.dockerJSON(ctx, "POST", "/networks/create", map[string]any{"Name": n.Name, "Driver": "bridge"}, nil); err != nil {
				return fmt.Errorf("Could not create the network %s: %v", n.Name, err)
			}
			cr.res.Created = append(cr.res.Created, "network "+n.Name)
		}
	}
	// Replacing: the original steps aside, kept under another name.
	if p.Mode == "replace" && cr.original != nil {
		orig := cr.original
		cr.step("Stopping %s and renaming it %s; it is kept.", orig.Name, p.Replaces)
		if err := c.dockerJSON(ctx, "POST", "/containers/"+orig.ID+"/stop?t=30", nil, nil); err != nil && !isNotModified(err) {
			return fmt.Errorf("Could not stop %s: %v", orig.Name, err)
		}
		if err := c.dockerJSON(ctx, "POST", "/containers/"+orig.ID+"/rename?name="+url.QueryEscape(p.Replaces), nil, nil); err != nil {
			cr.restart(orig)
			return fmt.Errorf("Could not rename %s: %v", orig.Name, err)
		}
		defer func() {
			if err == nil {
				return
			}
			back := context.WithoutCancel(ctx)
			if e := c.dockerJSON(back, "POST", "/containers/"+orig.ID+"/rename?name="+url.QueryEscape(orig.Name), nil, nil); e != nil {
				fmt.Fprintf(cr.out, "Could not give %s its name back: %v\n", p.Replaces, e)
				return
			}
			cr.restart(orig)
			fmt.Fprintf(cr.out, "Put the original %s back.\n", orig.Name)
		}()
	}
	body, extra := cr.createBody()
	cr.step("Creating the container %s.", p.Name)
	var created struct {
		ID string `json:"Id"`
	}
	if err := c.dockerJSON(ctx, "POST", "/containers/create?name="+url.QueryEscape(p.Name), body, &created); err != nil {
		return fmt.Errorf("Could not create the container: %v", err)
	}
	cr.res.Container = created.ID
	cr.res.Created = append(cr.res.Created, "container "+p.Name)
	for _, n := range extra {
		if err := c.dockerJSON(ctx, "POST", "/networks/"+url.PathEscape(n)+"/connect", map[string]any{"Container": created.ID}, nil); err != nil {
			return fmt.Errorf("Could not connect %s to %s: %v", p.Name, n, err)
		}
	}
	if r.Start || r.Test {
		cr.step("Starting %s.", p.Name)
		if err := c.dockerJSON(ctx, "POST", "/containers/"+created.ID+"/start", nil, nil); err != nil {
			return fmt.Errorf("Could not start the container: %v", err)
		}
	}
	return nil
}

func isNotModified(err error) bool {
	var d *dockerError
	return errors.As(err, &d) && d.Status == 304
}

func (cr *containerRestorer) restart(orig *containerInspect) {
	if orig.State.Running {
		_ = cr.c.dockerJSON(context.Background(), "POST", "/containers/"+orig.ID+"/start", nil, nil)
	}
}

// snapshotPathOf finds where a mount's data is in the snapshot.
func snapshotPathOf(m agentprotocol.ContainerManifest, volume, source string) string {
	for _, mt := range m.Mounts {
		if mt.Data && ((volume != "" && mt.Type == "volume" && mt.Name == volume) || (source != "" && mt.Type == "bind" && mt.Source == source)) {
			return mt.SnapshotPath
		}
	}
	return ""
}

// restorePath restores one directory (or file) of the snapshot into dir.
func (cr *containerRestorer) restorePath(ctx context.Context, from, dir, host string) error {
	if from == "" {
		return errors.New("The snapshot has no data for " + host)
	}
	kind, err := snapshotNodeType(ctx, cr.restic, cr.env, cr.r.Snapshot, from)
	if err != nil {
		return err
	}
	args := []string{"restore", cr.r.Snapshot + ":" + from, "--json", "-vv", "--target", dir}
	if kind != "dir" {
		dir = filepath.Dir(dir)
		args = []string{"restore", cr.r.Snapshot + ":" + path.Dir(from), "--json", "-vv", "--target", dir, "--include", "/" + path.Base(from)}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	plan := &agentprotocol.BackupRestorePlan{Items: []agentprotocol.BackupPlanItem{}}
	files, bytes, _, problems, err := runRestore(ctx, cr.restic, cr.env, args, dir, host, plan, sha256.New(), io.Discard)
	if err != nil {
		return fmt.Errorf("Could not restore %s: %v", host, err)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d items of %s were not restored completely, such as %s", len(problems), host, problems[0])
	}
	fmt.Fprintf(cr.out, "  %d files, %s.\n", files, size(bytes))
	return nil
}

// loadImage streams the image snapshot into docker load.
func (cr *containerRestorer) loadImage(ctx context.Context) error {
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(resticDump(ctx, cr.restic, cr.env, cr.r.ImageSnapshot, cr.manifest.ImageFile, pw))
	}()
	body, err := cr.c.dockerStream(ctx, "POST", "/images/load?quiet=1", pr, "application/x-tar")
	pr.Close()
	if err != nil {
		return fmt.Errorf("Could not load the image: %v", err)
	}
	defer body.Close()
	return jsonStreamError(body, "Could not load the image")
}

func (cr *containerRestorer) pull(ctx context.Context, ref string) error {
	image, tag := ref, ""
	if i := strings.LastIndex(ref, "@"); i < 0 {
		if j := strings.LastIndex(ref, ":"); j > strings.LastIndex(ref, "/") {
			image, tag = ref[:j], ref[j+1:]
		}
	}
	q := url.Values{"fromImage": {image}}
	if tag != "" {
		q.Set("tag", tag)
	}
	body, err := cr.c.dockerStream(ctx, "POST", "/images/create?"+q.Encode(), nil, "")
	if err != nil {
		return fmt.Errorf("Could not pull %s: %v", ref, err)
	}
	defer body.Close()
	return jsonStreamError(body, "Could not pull "+ref)
}

// jsonStreamError reads Docker's progress stream and returns its error.
func jsonStreamError(r io.Reader, prefix string) error {
	dec := json.NewDecoder(r)
	for {
		var msg struct {
			Error       string
			ErrorDetail struct{ Message string }
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("%s: %v", prefix, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("%s: %s", prefix, msg.Error)
		}
	}
}

// createBody builds the create request from the captured configuration,
// with mounts pointing at the restored data. It returns the networks to
// connect after creating.
func (cr *containerRestorer) createBody() (map[string]any, []string) {
	r, p, m := cr.r, cr.plan, cr.manifest
	config, _ := cr.inspect["Config"].(map[string]any)
	body := map[string]any{}
	for k, v := range config {
		body[k] = v
	}
	body["Image"] = cr.createRef
	if h, _ := body["Hostname"].(string); h != "" && strings.HasPrefix(m.ID, h) {
		delete(body, "Hostname")
	}
	labels := map[string]any{}
	if l, ok := body["Labels"].(map[string]any); ok {
		for k, v := range l {
			if r.Test && strings.HasPrefix(k, "com.docker.compose.") {
				continue
			}
			labels[k] = v
		}
	}
	labels["wemanageit.restored-from"] = r.Snapshot
	body["Labels"] = labels
	host := map[string]any{}
	if h, ok := cr.inspect["HostConfig"].(map[string]any); ok {
		for k, v := range h {
			host[k] = v
		}
	}
	mounts := []map[string]any{}
	for _, mt := range m.Mounts {
		switch {
		case mt.Type == "volume" && cr.volumes[mt.Name] != "":
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": cr.volumes[mt.Name], "Target": mt.Destination, "ReadOnly": mt.ReadOnly})
		case mt.Type == "volume":
			mounts = append(mounts, map[string]any{"Type": "volume", "Source": mt.Name, "Target": mt.Destination, "ReadOnly": mt.ReadOnly})
		case mt.Type == "bind" && cr.binds[mt.Source] != "":
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": cr.binds[mt.Source], "Target": mt.Destination, "ReadOnly": mt.ReadOnly})
		case mt.Type == "bind" && !r.Test:
			mounts = append(mounts, map[string]any{"Type": "bind", "Source": mt.Source, "Target": mt.Destination, "ReadOnly": mt.ReadOnly})
		}
	}
	// tmpfs and other mounts given with --mount stay as they were.
	if old, ok := host["Mounts"].([]any); ok {
		for _, o := range old {
			om, _ := o.(map[string]any)
			if t, _ := om["Type"].(string); t != "volume" && t != "bind" {
				mounts = append(mounts, om)
			}
		}
	}
	delete(host, "Binds")
	delete(host, "Links")
	delete(host, "VolumesFrom")
	host["Mounts"] = mounts
	if r.DropPorts || r.Test {
		delete(host, "PortBindings")
		host["PublishAllPorts"] = false
	}
	extra := []string{}
	if r.Test {
		host["NetworkMode"] = "none"
		host["RestartPolicy"] = map[string]any{"Name": "no"}
		host["AutoRemove"] = false
		return withHost(body, host, nil), extra
	}
	nets, _ := cr.inspect["NetworkSettings"].(map[string]any)
	endpoints, _ := nets["Networks"].(map[string]any)
	mode, _ := host["NetworkMode"].(string)
	names := slices.Sorted(mapsKeys(endpoints))
	sort.SliceStable(names, func(i, j int) bool { return names[i] == mode && names[j] != mode })
	var networking map[string]any
	for i, n := range names {
		if n == "bridge" || n == "host" || n == "none" {
			continue
		}
		if i == 0 && n == mode {
			ep := map[string]any{}
			if e, ok := endpoints[n].(map[string]any); ok {
				if a, ok := e["Aliases"]; ok {
					ep["Aliases"] = a
				}
				if p.Mode == "replace" {
					if ipam, ok := e["IPAMConfig"]; ok {
						ep["IPAMConfig"] = ipam
					}
				}
			}
			networking = map[string]any{"EndpointsConfig": map[string]any{n: ep}}
			continue
		}
		extra = append(extra, n)
	}
	return withHost(body, host, networking), extra
}

func withHost(body, host, networking map[string]any) map[string]any {
	body["HostConfig"] = host
	if networking != nil {
		body["NetworkingConfig"] = networking
	}
	return body
}

// watch checks a restore test's container stays up for the window and,
// when its image has a health check, becomes healthy.
func (cr *containerRestorer) watch(ctx context.Context) (string, string) {
	window := cr.r.Window
	if window <= 0 {
		window = 30
	}
	deadline := time.Now().Add(time.Duration(window) * time.Second)
	health := ""
	for {
		ct, err := cr.c.inspectContainer(ctx, cr.res.Container)
		if err != nil {
			return "failed", "Could not check the restored container: " + err.Error()
		}
		if ct.State.Health != nil {
			health = ct.State.Health.Status
			cr.res.Health = health
		}
		switch {
		case !ct.State.Running:
			return "failed", fmt.Sprintf("The restored container stopped (%s, exit code %d)", ct.State.Status, ct.State.ExitCode)
		case health == "unhealthy":
			return "failed", "The restored container's health check reports unhealthy"
		case time.Now().After(deadline) && (health == "" || health == "healthy"):
			if health == "healthy" {
				return "passed", fmt.Sprintf("the restored container ran for %ds and is healthy", window)
			}
			return "passed", fmt.Sprintf("the restored container ran for %ds (its image has no health check)", window)
		case time.Now().After(deadline.Add(2 * time.Minute)):
			return "failed", "The restored container's health check did not report healthy"
		}
		select {
		case <-ctx.Done():
			return "failed", "The restore test was canceled"
		case <-time.After(2 * time.Second):
		}
	}
}

// removeTest removes what a restore test created, whatever happened.
func (cr *containerRestorer) removeTest() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	ok := true
	if cr.res.Container != "" {
		if err := cr.c.dockerJSON(ctx, "DELETE", "/containers/"+cr.res.Container+"?force=true&v=true", nil, nil); err != nil && !notFound(err) {
			ok = false
			fmt.Fprintf(cr.out, "Could not remove the test container: %v\n", err)
		}
	}
	for _, name := range cr.volumes {
		if err := cr.c.dockerJSON(ctx, "DELETE", "/volumes/"+url.PathEscape(name)+"?force=true", nil, nil); err != nil && !notFound(err) {
			ok = false
			fmt.Fprintf(cr.out, "Could not remove the test volume %s: %v\n", name, err)
		}
	}
	cr.res.CleanedUp = ok
	if ok {
		fmt.Fprintf(cr.out, "Removed the test container and its volumes.\n")
	}
}
