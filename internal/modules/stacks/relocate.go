package stacks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Relocate Stack moves an adopted Stack out of the directory another tool
// kept it in, into the Server's projects directory. This file is the part
// that runs on the Server: on its agent, or in Core for Core's own engine.
// Core drives it (relocaterun.go): preview, copy, start, check, and restore
// when anything fails. The old directory is only read until the person asks
// to remove it, and then only when this Server recorded the move itself.

// relocateDir, in the projects directory, holds copies being made, copies
// set aside after a failure and the record of each project's moves. A
// project's name never starts with a dot.
const relocateDir = ".relocate"

// relocateMargin is the space a copy leaves free besides its own size.
const relocateMargin = 64 << 20

// RunDirs are the directories this Server lets a Stack of host files run
// in dir under: its projects directory, where Relocate Stack moves Stacks,
// or the ones allowed with WMI_STACK_DIRS.
func (m *Module) RunDirs(dir string) []string {
	if m.ProjectsDir != "" {
		if base, err := filepath.Abs(m.ProjectsDir); err == nil {
			if _, err := allowedDirectory(dir, []string{base}); err == nil {
				return []string{base}
			}
		}
	}
	return m.StackDirs
}

// relocateContainer is a container as docker inspect shows it.
type relocateContainer struct {
	ID    string `json:"Id"`
	Name  string
	State struct {
		Status     string
		Running    bool
		Restarting bool
		Health     *struct{ Status string }
	}
	Config struct{ Labels map[string]string }
	Mounts []struct{ Type, Name, Source string }
}

func (c relocateContainer) project() string { return c.Config.Labels["com.docker.compose.project"] }
func (c relocateContainer) service() string { return c.Config.Labels["com.docker.compose.service"] }
func (c relocateContainer) name() string    { return strings.TrimPrefix(c.Name, "/") }

// relocateEnv is the environment docker runs in.
func relocateEnv(endpoint string) []string {
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "DOCKER_HOST=" + endpoint, "COMPOSE_DISABLE_ENV_FILE=1"}
	if runtime.GOOS == "windows" {
		for _, key := range []string{"SystemRoot", "ProgramData", "ProgramFiles"} {
			env = append(env, key+"="+os.Getenv(key))
		}
	}
	return env
}

// docker runs one docker command, its output to out, or returned when out
// is nil.
func (m *Module) docker(ctx context.Context, dir string, env []string, out io.Writer, args ...string) ([]byte, error) {
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	cmd := command(ctx, "docker", args...)
	platform.IsolateCommand(cmd)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, 5*time.Second
	if out == nil {
		cmd.Stderr = io.Discard
		return cmd.Output()
	}
	cmd.Stdout, cmd.Stderr = out, out
	return nil, cmd.Run()
}

// engineContainers inspects every container of the engine, stopped ones
// included.
func (m *Module) engineContainers(ctx context.Context, env []string) ([]relocateContainer, error) {
	var last error
	// A container removed between listing and inspecting fails the inspect.
	for range 3 {
		ids, err := m.docker(ctx, os.TempDir(), env, nil, "ps", "--all", "--quiet", "--no-trunc")
		if err != nil {
			return nil, fmt.Errorf("Could not list the Server's containers: %w", err)
		}
		list := strings.Fields(string(ids))
		if len(list) == 0 {
			return nil, nil
		}
		raw, err := m.docker(ctx, os.TempDir(), env, nil, append([]string{"inspect", "--type", "container"}, list...)...)
		if err != nil {
			last = err
			continue
		}
		var out []relocateContainer
		if err = json.Unmarshal(raw, &out); err != nil {
			return nil, fmt.Errorf("Could not read the Server's containers: %w", err)
		}
		return out, nil
	}
	return nil, fmt.Errorf("Could not inspect the Server's containers: %w", last)
}

func ofProject(all []relocateContainer, project string) []relocateContainer {
	out := []relocateContainer{}
	for _, c := range all {
		if c.project() == project && !strings.EqualFold(c.Config.Labels["com.docker.compose.oneoff"], "true") {
			out = append(out, c)
		}
	}
	return out
}

// relocation is a checked request on this Server.
type relocation struct {
	in agentprotocol.RelocateRequest
	// base is the projects directory, root the project's directory in it
	// and destination where Compose will run.
	base, root, destination string
	// real is the source without symbolic links.
	real string
	opts ExecutionOptions
	env  environments.Environment
}

func (r relocation) inSource(p string) bool {
	return p != "" && (under(p, r.in.Source) || under(p, r.real))
}

func (m *Module) relocation(in agentprotocol.RelocateRequest, env environments.Environment) (relocation, error) {
	r := relocation{in: in, env: env, real: in.Source}
	if !projectName.MatchString(in.Project) || in.EnvironmentID != "" && !uuidPattern.MatchString(in.EnvironmentID) || in.RunDirectory != "" && !cleanRelative(in.RunDirectory) {
		return r, errors.New("Invalid project to relocate")
	}
	if !cleanAbsolute(in.Source) {
		return r, errors.New("The directory to move is a clean absolute path on the Server")
	}
	if len(in.Options) > 0 && json.Unmarshal(in.Options, &r.opts) != nil {
		return r, errors.New("Invalid Stack settings")
	}
	if m.ProjectsDir == "" {
		return r, errors.New("This Server has no projects directory to move Stacks into. Set WMI_PROJECTS=/var/lib/wemanageit-agent/projects for the agent (or run install.sh --update-options --projects), then restart it")
	}
	base, err := filepath.Abs(m.ProjectsDir)
	if err != nil {
		return r, err
	}
	r.base = base
	r.root = filepath.Join(base, filepath.FromSlash(path.Join(in.EnvironmentID, in.Project)))
	r.destination = filepath.Join(r.root, filepath.FromSlash(in.RunDirectory))
	if real, err := filepath.EvalSymlinks(in.Source); err == nil {
		r.real = real
	}
	return r, nil
}

// flat is the project's name in relocateDir.
func (r relocation) flat() string {
	if r.in.EnvironmentID != "" {
		return r.in.EnvironmentID + "_" + r.in.Project
	}
	return r.in.Project
}

func (r relocation) recordFile() string {
	return filepath.Join(r.base, relocateDir, "records", r.flat()+".json")
}

func (r relocation) records() ([]agentprotocol.RelocateRecord, error) {
	raw, err := os.ReadFile(r.recordFile())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []agentprotocol.RelocateRecord
	return out, json.Unmarshal(raw, &out)
}

func (r relocation) saveRecords(list []agentprotocol.RelocateRecord) error {
	if err := os.MkdirAll(filepath.Dir(r.recordFile()), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	tmp := r.recordFile() + ".new"
	if err = os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, r.recordFile())
}

// checkSource says why a directory cannot be moved, before it is read. A
// restricted agent copies only directories it allows with WMI_STACK_DIRS:
// container labels, which Core could set, do not vouch for one there.
func (m *Module) checkSource(r relocation, mine []relocateContainer) string {
	info, err := os.Stat(r.in.Source)
	if err != nil {
		return "The directory " + r.in.Source + " cannot be read on this Server"
	}
	if !info.IsDir() {
		return r.in.Source + " is not a directory"
	}
	base := r.base
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	switch {
	case under(r.real, base):
		return "The Stack already runs from this Server's projects directory"
	case under(base, r.real):
		return "This Server's projects directory is inside " + r.in.Source + ", so that directory cannot be moved into it"
	case strings.Count(filepath.ToSlash(r.real), "/") < 2:
		return r.in.Source + " is a top-level directory of the Server and may hold more than this Stack"
	}
	if _, err := allowedDirectory(r.in.Source, m.StackDirs); err == nil {
		return ""
	}
	if m.ConfineFiles {
		return "This agent runs with -docker-restricted, so it copies only directories allowed with WMI_STACK_DIRS. Allow " + r.in.Source + " (install.sh --update-options --stack-dirs), move the Stack, then drop it again"
	}
	for _, c := range mine {
		if dir := path.Clean(c.Config.Labels["com.docker.compose.project.working_dir"]); dir == r.in.Source || dir == r.real {
			return ""
		}
	}
	return "The Stack's containers do not run from " + r.in.Source + " and this Server does not allow it with WMI_STACK_DIRS, so it is not copied"
}

// declaredMount is a volume a service's Compose file declares.
type declaredMount struct {
	service, source string
	bind            bool
}

// declaredMounts reads the volumes of a Compose file's services, with
// variables expanded, and the devices its named volumes bind.
func declaredMounts(text string, values map[string]string) []declaredMount {
	var doc struct {
		Services map[string]struct {
			Volumes []any `yaml:"volumes"`
		} `yaml:"services"`
		Volumes map[string]struct {
			DriverOpts map[string]any `yaml:"driver_opts"`
		} `yaml:"volumes"`
	}
	if yaml.Unmarshal([]byte(text), &doc) != nil {
		return nil
	}
	out := []declaredMount{}
	for service, s := range doc.Services {
		for _, v := range s.Volumes {
			switch v := v.(type) {
			case string:
				source, _, ok := strings.Cut(environments.Interpolate(v, values), ":")
				if !ok || source == "" {
					continue
				}
				out = append(out, declaredMount{service, source, strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/") || strings.HasPrefix(source, "~")})
			case map[string]any:
				kind, _ := v["type"].(string)
				source, _ := v["source"].(string)
				if source = environments.Interpolate(source, values); source != "" && (kind == "bind" || kind == "volume") {
					out = append(out, declaredMount{service, source, kind == "bind"})
				}
			}
		}
	}
	for name, v := range doc.Volumes {
		if device, _ := v.DriverOpts["device"].(string); device != "" {
			if device = environments.Interpolate(device, values); strings.HasPrefix(device, "/") {
				out = append(out, declaredMount{"volume " + name, device, true})
			}
		}
	}
	slices.SortFunc(out, func(a, b declaredMount) int {
		return strings.Compare(a.service+"\x00"+a.source, b.service+"\x00"+b.source)
	})
	return out
}

// mountList gathers mounts with the services that use them.
type mountList []agentprotocol.RelocateMount

func (l *mountList) add(kind, source, service string) {
	for i := range *l {
		if (*l)[i].Kind == kind && (*l)[i].Source == source {
			if service != "" && !slices.Contains((*l)[i].Services, service) {
				(*l)[i].Services = append((*l)[i].Services, service)
			}
			return
		}
	}
	services := []string{}
	if service != "" {
		services = append(services, service)
	}
	*l = append(*l, agentprotocol.RelocateMount{Kind: kind, Source: source, Services: services})
}

var anonymousVolume = regexp.MustCompile(`^[0-9a-f]{64}$`)

// composeFilesOf and envFilesOf are the files on the Server a Stack's
// Compose runs with.
func (r relocation) composeFilesOf() []string {
	c := r.opts.Configuration
	if c.Source != "git" || c.Git == nil {
		return c.HostFiles
	}
	out := []string{}
	for _, f := range c.Git.FilePaths {
		out = append(out, filepath.Join(r.in.Source, filepath.FromSlash(f)))
	}
	return out
}

func (r relocation) envFilesOf() []string {
	c := r.opts.Configuration
	if c.Source != "git" {
		return c.HostEnvFiles
	}
	out := []string{}
	for _, f := range c.AdditionalEnvFiles {
		out = append(out, filepath.Join(r.in.Source, filepath.FromSlash(f.Path)))
	}
	return append(out, filepath.Join(r.in.Source, filepath.FromSlash(c.envFilePath())))
}

func regularFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

func regularFiles(list []string) []string {
	out := []string{}
	for _, p := range list {
		if regularFile(p) {
			out = append(out, p)
		}
	}
	return out
}

func quoteSome(names []string) string {
	if len(names) >= maxTreeNames {
		return strings.Join(names, ", ") + " and more"
	}
	return strings.Join(names, ", ")
}

// relocatePreview reads what a relocation would do. It changes nothing.
func (m *Module) relocatePreview(ctx context.Context, r relocation) (agentprotocol.RelocatePreview, error) {
	p := agentprotocol.RelocatePreview{Source: r.in.Source, Destination: r.destination, FreeBytes: -1, Containers: []agentprotocol.RelocateContainer{},
		Moves: []agentprotocol.RelocateMount{}, Stays: []agentprotocol.RelocateMount{}, Blockers: []string{}, Warnings: []string{}, ComposeFiles: []string{}, EnvFiles: []string{}}
	block := func(format string, args ...any) { p.Blockers = append(p.Blockers, fmt.Sprintf(format, args...)) }
	warn := func(format string, args ...any) { p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...)) }
	all, err := m.engineContainers(ctx, relocateEnv(r.env.Endpoint))
	if err != nil {
		return p, err
	}
	mine := ofProject(all, r.in.Project)
	running := false
	for _, c := range mine {
		p.Containers = append(p.Containers, agentprotocol.RelocateContainer{ID: c.ID, Name: c.name(), Service: c.service(), Running: c.State.Running})
		running = running || c.State.Running
		if len(p.ComposeFiles) == 0 {
			p.ComposeFiles = append(p.ComposeFiles, splitList(c.Config.Labels["com.docker.compose.project.config_files"])...)
			p.EnvFiles = append(p.EnvFiles, splitList(c.Config.Labels["com.docker.compose.project.environment_file"])...)
		}
	}
	if reason := m.checkSource(r, mine); reason != "" {
		block("%s", reason)
		return p, nil
	}
	for _, c := range all {
		if c.project() == r.in.Project {
			continue
		}
		uses := r.inSource(path.Clean(c.Config.Labels["com.docker.compose.project.working_dir"]))
		for _, mount := range c.Mounts {
			uses = uses || mount.Type == "bind" && r.inSource(mount.Source)
		}
		if uses {
			block("The container %s, which is not part of this Stack, also uses %s", c.name(), r.in.Source)
		}
	}

	// What the Stack mounts: as its Compose files declare it and as its
	// containers have it, which also covers included files.
	values := map[string]string{}
	for _, f := range regularFiles(append(slices.Clone(p.EnvFiles), r.envFilesOf()...)) {
		if b, ok := readSmall(f); ok {
			for k, v := range parseEnv(string(b)) {
				values[k] = v
			}
		}
	}
	for k, v := range parseEnv(r.opts.Configuration.EnvFile) {
		values[k] = v
	}
	for k, v := range r.opts.Variables {
		values[k] = v
	}
	texts := []string{}
	for _, f := range r.composeFilesOf() {
		if b, ok := readSmall(f); ok {
			texts = append(texts, string(b))
		}
	}
	if len(texts) == 0 && r.in.Definition != "" {
		texts = append(texts, r.in.Definition)
	}
	var moves, stays mountList
	for _, text := range texts {
		for _, d := range declaredMounts(text, values) {
			switch {
			case !d.bind:
				stays.add("volume", d.source, d.service)
			case strings.HasPrefix(d.source, "~"):
				stays.add("bind", d.source, d.service)
			case strings.HasPrefix(d.source, "/"):
				if r.inSource(path.Clean(d.source)) {
					block("%s mounts %s by its absolute path, which would keep using the old directory. Write it as a path relative to the Compose file first", d.service, d.source)
					continue
				}
				stays.add("bind", path.Clean(d.source), d.service)
			default:
				full := path.Join(r.in.Source, d.source)
				if !r.inSource(full) {
					block("%s mounts %s, which is outside the Stack's directory (%s) and would point somewhere else after the move", d.service, d.source, full)
					continue
				}
				moves.add("bind", full, d.service)
			}
		}
	}
	declaredVolume := func(name string) string {
		return strings.TrimPrefix(name, r.in.Project+"_")
	}
	for _, c := range mine {
		for _, mount := range c.Mounts {
			switch {
			case mount.Type == "bind" && r.inSource(mount.Source):
				source := mount.Source
				if !under(source, r.in.Source) {
					source = r.in.Source + strings.TrimPrefix(source, r.real)
				}
				moves.add("bind", source, c.service())
			case mount.Type == "bind":
				stays.add("bind", mount.Source, c.service())
			case mount.Type == "volume" && !anonymousVolume.MatchString(mount.Name):
				stays.add("volume", declaredVolume(mount.Name), c.service())
			}
		}
	}
	p.Moves, p.Stays = append(p.Moves, moves...), append(p.Stays, stays...)

	size, err := measureTree(ctx, r.real, true)
	if err != nil {
		return p, fmt.Errorf("Could not read %s: %w", r.in.Source, err)
	}
	p.SizeBytes, p.Files = size.Bytes, size.Files
	if len(size.Unreadable) > 0 {
		block("Files that cannot be read on this Server: %s", quoteSome(size.Unreadable))
	}
	if len(size.Special) > 0 {
		block("Devices cannot be copied: %s", quoteSome(size.Special))
	}
	if len(size.Mounted) > 0 {
		warn("Another file system is mounted at %s. Its files are copied into the new directory, and the mount stays where it is", quoteSome(size.Mounted))
	}
	if len(size.Links) > 0 {
		warn("These symbolic links name the old directory and keep pointing at it: %s", quoteSome(size.Links))
	}
	if !relocateKeepsOwners {
		warn("File owners and extended attributes are kept on Linux only")
	}
	if empty, err := emptyOrMissing(r.root); err != nil {
		block("The new directory %s cannot be read: %v", r.root, err)
	} else if !empty {
		block("The new directory %s exists and is not empty. Move what it holds away on the Server first", r.root)
	}
	for at := r.base; ; at = filepath.Dir(at) {
		if _, err := os.Stat(at); err == nil {
			if free, ok := freeSpace(at); ok {
				p.FreeBytes = free
				if need := size.Bytes + size.Bytes/20 + relocateMargin; free < need {
					block("Not enough space: the copy needs %s and %s has %s free", sizeText(need), r.base, sizeText(free))
				}
			}
			break
		}
		if filepath.Dir(at) == at {
			break
		}
	}
	if running {
		// About 100 MiB and 2,000 files a second, besides stopping and
		// starting.
		p.DowntimeSeconds = 20 + size.Bytes/(100<<20) + size.Files/2000
	}
	return p, nil
}

// Relocate runs one operation of a relocation on this Server. The preview
// is the answer of RelocatePreviewOp only.
func (m *Module) Relocate(ctx context.Context, op string, in agentprotocol.RelocateRequest, env environments.Environment, out io.Writer) (*agentprotocol.RelocatePreview, error) {
	r, err := m.relocation(in, env)
	if err != nil {
		if op == agentprotocol.RelocatePreviewOp && m.ProjectsDir == "" {
			return &agentprotocol.RelocatePreview{Source: in.Source, FreeBytes: -1, Containers: []agentprotocol.RelocateContainer{}, Moves: []agentprotocol.RelocateMount{},
				Stays: []agentprotocol.RelocateMount{}, Blockers: []string{err.Error()}, Warnings: []string{}, ComposeFiles: []string{}, EnvFiles: []string{}}, nil
		}
		return nil, err
	}
	switch op {
	case agentprotocol.RelocatePreviewOp:
		p, err := m.relocatePreview(ctx, r)
		return &p, err
	case agentprotocol.RelocateCopyOp:
		return nil, m.relocateCopy(ctx, r, out)
	case agentprotocol.RelocateCheckOp:
		return nil, m.relocateCheck(ctx, r, out)
	case agentprotocol.RelocateRestoreOp:
		return nil, m.relocateRestore(ctx, r, out)
	case agentprotocol.RelocateRemoveOp:
		return nil, m.relocateRemove(ctx, r, out)
	}
	return nil, errors.New("Unknown relocation step")
}

// relocateCopies are the copies running here by their run, so a restore
// asked for after Core lost track of one ends it first.
var relocateCopies sync.Map

type relocateRunning struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// relocateCopy stops the project and copies its directory into place. When
// anything fails, the containers it stopped are started again.
func (m *Module) relocateCopy(ctx context.Context, r relocation, out io.Writer) (err error) {
	if r.in.Run == "" {
		return errors.New("A relocation names its execution")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mine := &relocateRunning{cancel, make(chan struct{})}
	if _, busy := relocateCopies.LoadOrStore(r.in.Run, mine); busy {
		return errors.New("This Stack is already being copied")
	}
	defer close(mine.done)
	defer relocateCopies.Delete(r.in.Run)
	p, err := m.relocatePreview(ctx, r)
	if err != nil {
		return err
	}
	if len(p.Blockers) > 0 {
		return errors.New(strings.Join(p.Blockers, ". "))
	}
	env := relocateEnv(r.env.Endpoint)
	running := []string{}
	for _, c := range p.Containers {
		if c.Running {
			running = append(running, c.ID)
		}
	}
	defer func() {
		if err == nil || len(running) == 0 {
			return
		}
		// The task may have been cancelled: the containers start anyway.
		again, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		if failed := m.startContainers(again, env, running); len(failed) > 0 {
			err = fmt.Errorf("%w. The original directory is unchanged, but these containers did not start again: %s", err, strings.Join(failed, ", "))
			return
		}
		err = fmt.Errorf("%w. The original directory is unchanged and the Stack was started again from it", err)
	}()
	if len(running) > 0 {
		fmt.Fprintf(out, "Stopping %s.\n", r.in.Project)
		if _, err = m.docker(ctx, os.TempDir(), env, out, "compose", "--ansi", "never", "--project-name", r.in.Project, "stop"); err != nil {
			return fmt.Errorf("Could not stop the Stack: %w", err)
		}
		after, err := m.engineContainers(ctx, env)
		if err != nil {
			return err
		}
		for _, c := range ofProject(after, r.in.Project) {
			if c.State.Running {
				return fmt.Errorf("The container %s still runs, so its files could change while they are copied", c.name())
			}
		}
	}
	work := filepath.Join(r.base, relocateDir, "copying")
	if err = os.MkdirAll(work, 0o700); err != nil {
		return fmt.Errorf("Could not write into the projects directory: %w", err)
	}
	// Copies of this project an earlier process never finished.
	if left, err := filepath.Glob(filepath.Join(work, r.flat()+"@*")); err == nil {
		for _, dir := range left {
			_ = os.RemoveAll(dir)
		}
	}
	stage, err := os.MkdirTemp(work, r.flat()+"@")
	if err != nil {
		return fmt.Errorf("Could not write into the projects directory: %w", err)
	}
	// Only this run's own unfinished copy is ever cleared here.
	defer os.RemoveAll(stage)
	project := filepath.Join(stage, "project")
	target := filepath.Join(project, filepath.FromSlash(r.in.RunDirectory))
	if r.in.RunDirectory != "" {
		if err = os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
	}
	started := time.Now()
	fmt.Fprintf(out, "Copying %s (%d files, %s) to %s.\n", r.in.Source, p.Files, sizeText(p.SizeBytes), r.destination)
	if err = copyTree(ctx, r.real, target, p.SizeBytes, out); err != nil {
		return fmt.Errorf("The copy failed: %w", err)
	}
	how := "count and sizes"
	if r.in.Checksums {
		how = "checksums"
		fmt.Fprintln(out, "Comparing checksums.")
	}
	files, bytes, err := verifyTree(ctx, r.real, target, r.in.Checksums)
	if err != nil {
		return fmt.Errorf("The copy does not match the original: %w", err)
	}
	fmt.Fprintf(out, "Copied and verified by %s: %d files, %s, in %s.\n", how, files, sizeText(bytes), time.Since(started).Round(time.Second))
	list, err := r.records()
	if err != nil {
		return fmt.Errorf("Could not read this Server's record of moved Stacks: %w", err)
	}
	if err = os.MkdirAll(filepath.Dir(r.root), 0o750); err != nil {
		return err
	}
	// Recorded first: a copy in place without a record could not be undone.
	list = append(list, agentprotocol.RelocateRecord{Run: r.in.Run, From: r.in.Source, To: r.destination, At: time.Now().UTC()})
	if err = r.saveRecords(list); err != nil {
		return fmt.Errorf("Could not record the move: %w", err)
	}
	if err = putInPlace(project, r.root); err != nil {
		_ = r.saveRecords(list[:len(list)-1])
		return fmt.Errorf("Could not put the copy into place: %w", err)
	}
	return nil
}

// putInPlace renames the finished copy to the project's directory, which
// is missing or empty.
func putInPlace(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		// Remove takes only an empty directory.
		if err := os.Remove(to); err != nil {
			return err
		}
	}
	return os.Rename(from, to)
}

// startContainers starts containers by ID, returning the ones that did
// not. One that shares another's network starts only after it, so what
// fails is tried again while others still start.
func (m *Module) startContainers(ctx context.Context, env, ids []string) []string {
	left := ids
	for len(left) > 0 {
		failed := []string{}
		for _, id := range left {
			if _, err := m.docker(ctx, os.TempDir(), env, nil, "start", id); err != nil {
				failed = append(failed, id)
			}
		}
		if len(failed) == len(left) {
			return failed
		}
		left = failed
	}
	return nil
}

// Checking that a Stack came up.
var (
	relocateSettle = 5 * time.Second
	relocateWait   = 2 * time.Minute
	relocatePoll   = 2 * time.Second
)

// relocateCheck waits until every service that ran before runs again from
// the new directory. A health check still starting after the wait passes: it
// has not failed.
func (m *Module) relocateCheck(ctx context.Context, r relocation, out io.Writer) error {
	want := map[string]bool{}
	if !r.in.Stopped {
		for _, c := range r.in.Containers {
			if c.Running {
				want[c.Service] = true
			}
		}
	}
	env := relocateEnv(r.env.Endpoint)
	began, good := time.Now(), time.Time{}
	for {
		all, err := m.engineContainers(ctx, env)
		if err != nil {
			return err
		}
		mine := ofProject(all, r.in.Project)
		problem, starting := "", false
		up := map[string]bool{}
		for _, c := range mine {
			for _, mount := range c.Mounts {
				if mount.Type == "bind" && r.inSource(mount.Source) {
					return fmt.Errorf("The container %s still mounts %s from the old directory", c.name(), mount.Source)
				}
			}
			if !want[c.service()] {
				continue
			}
			switch {
			case c.State.Restarting:
				problem = "The container " + c.name() + " keeps restarting"
			case !c.State.Running:
				problem = "The container " + c.name() + " is " + c.State.Status
			case c.State.Health != nil && c.State.Health.Status == "unhealthy":
				problem = "The container " + c.name() + " is unhealthy"
			default:
				up[c.service()] = true
				starting = starting || c.State.Health != nil && c.State.Health.Status == "starting"
			}
		}
		if len(mine) == 0 {
			problem = "The Stack has no containers"
		}
		for service := range want {
			if problem == "" && !up[service] {
				problem = "The service " + service + " has no running container"
			}
		}
		waited := time.Since(began)
		switch {
		case problem != "":
			good = time.Time{}
			if waited >= relocateWait {
				return errors.New(problem)
			}
		case len(want) == 0:
			fmt.Fprintln(out, "The Stack's containers were created from the new directory and left stopped.")
			return nil
		case good.IsZero():
			good = time.Now()
		case time.Since(good) >= relocateSettle && (!starting || waited >= relocateWait):
			if starting {
				fmt.Fprintln(out, "Some health checks are still starting.")
			}
			fmt.Fprintf(out, "%d services run from the new directory.\n", len(want))
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(relocatePoll):
		}
	}
}

// relocateRestore undoes a run: its copy is set aside, never deleted, and
// the project runs from the old directory again. It is safe to repeat and
// to call when the copy never finished.
func (m *Module) relocateRestore(ctx context.Context, r relocation, out io.Writer) error {
	if v, ok := relocateCopies.Load(r.in.Run); ok {
		running := v.(*relocateRunning)
		running.cancel()
		select {
		case <-running.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	env := relocateEnv(r.env.Endpoint)
	all, err := m.engineContainers(ctx, env)
	if err != nil {
		return err
	}
	present := map[string]relocateContainer{}
	for _, c := range ofProject(all, r.in.Project) {
		present[c.ID] = c
	}
	same := len(present) == len(r.in.Containers)
	running, services := []string{}, []string{}
	for _, c := range r.in.Containers {
		if _, ok := present[c.ID]; !ok {
			same = false
		}
		if c.Running {
			running = append(running, c.ID)
			if !slices.Contains(services, c.Service) {
				services = append(services, c.Service)
			}
		}
	}
	list, err := r.records()
	if err != nil {
		return fmt.Errorf("Could not read this Server's record of moved Stacks: %w", err)
	}
	if i := slices.IndexFunc(list, func(x agentprotocol.RelocateRecord) bool { return x.Run == r.in.Run && r.in.Run != "" }); i >= 0 {
		if !same {
			_, _ = m.docker(ctx, os.TempDir(), env, out, "compose", "--ansi", "never", "--project-name", r.in.Project, "stop")
		}
		aside := filepath.Join(r.base, relocateDir, "set-aside")
		if err = os.MkdirAll(aside, 0o700); err != nil {
			return err
		}
		aside = filepath.Join(aside, r.flat()+"-"+time.Now().UTC().Format("20060102-150405"))
		if err = os.Rename(r.root, aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("Could not set the copy aside: %w", err)
		} else if err == nil {
			fmt.Fprintf(out, "The copy was set aside in %s.\n", aside)
		}
		if err = r.saveRecords(slices.Delete(list, i, i+1)); err != nil {
			return err
		}
	}
	if len(r.in.Containers) == 0 {
		return nil
	}
	if same {
		if failed := m.startContainers(ctx, env, running); len(failed) > 0 {
			return fmt.Errorf("These containers did not start again: %s", strings.Join(failed, ", "))
		}
	} else if err = m.composeFromSource(ctx, r, env, services, out); err != nil {
		return err
	}
	if len(running) > 0 {
		fmt.Fprintf(out, "The Stack was started again from %s.\n", r.in.Source)
	}
	return nil
}

// composeFromSource creates the project's containers again from the old
// directory, with the files Compose recorded for them. It writes nothing
// there and pulls nothing: the images are still on the Server.
func (m *Module) composeFromSource(ctx context.Context, r relocation, env, services []string, out io.Writer) error {
	all, err := m.engineContainers(ctx, env)
	if err != nil {
		return err
	}
	// The old directory is one a move of this project may be undone to.
	if reason := m.checkSource(r, ofProject(all, r.in.Project)); reason != "" && m.ConfineFiles {
		return errors.New(reason)
	}
	c := r.opts.Configuration
	files := regularFiles(r.in.ComposeFiles)
	if len(files) == 0 || len(files) != len(r.in.ComposeFiles) {
		files = regularFiles(r.composeFilesOf())
	}
	if len(files) == 0 {
		return fmt.Errorf("The Stack's Compose files are no longer in %s", r.in.Source)
	}
	envFiles := regularFiles(r.in.EnvFiles)
	if len(envFiles) == 0 {
		envFiles = regularFiles(r.envFilesOf())
	}
	if dotenv := filepath.Join(r.in.Source, ".env"); len(envFiles) == 0 && regularFile(dotenv) {
		envFiles = append(envFiles, dotenv)
	}
	base := []string{"compose", "--ansi", "never", "--project-name", r.in.Project, "--project-directory", r.in.Source}
	for _, f := range files {
		base = append(base, "--file", f)
	}
	for _, f := range envFiles {
		base = append(base, "--env-file", f)
	}
	if c.EnvFile != "" {
		dir, err := os.MkdirTemp("", "wmi-relocate-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		p := filepath.Join(dir, "stack.env")
		if err = os.WriteFile(p, []byte(c.EnvFile), 0o600); err != nil {
			return err
		}
		base = append(base, "--env-file", p)
	}
	base = append(base, c.Arguments["global"]...)
	for k, v := range r.opts.Variables {
		if validVariable(k) {
			env = append(env, k+"="+v)
		}
	}
	in := execution{Name: r.in.Project, Environment: r.env}
	if r.opts.Security != nil {
		in.Environment.Security = in.Environment.Security.Union(*r.opts.Security)
	}
	if in.Environment.Security.Any() {
		if err := m.checkResolved(ctx, in, base, r.in.Source, env); err != nil {
			return err
		}
	}
	args := append(base, "up", "--force-recreate", "--no-build", "--pull", "never")
	if len(services) == 0 {
		args = append(args, "--no-start")
	} else {
		args = append(append(args, "-d"), services...)
	}
	fmt.Fprintf(out, "Creating the Stack's containers again from %s.\n", r.in.Source)
	if _, err := m.docker(ctx, r.in.Source, env, out, args...); err != nil {
		return fmt.Errorf("The Stack could not be started again from %s: %w", r.in.Source, err)
	}
	return nil
}

// relocateRemove deletes the old directory of a move this Server recorded,
// when nothing on it uses the directory any more.
func (m *Module) relocateRemove(ctx context.Context, r relocation, out io.Writer) error {
	list, err := r.records()
	if err != nil {
		return fmt.Errorf("Could not read this Server's record of moved Stacks: %w", err)
	}
	i := slices.IndexFunc(list, func(x agentprotocol.RelocateRecord) bool { return x.From == r.in.Source })
	if i < 0 {
		return fmt.Errorf("%s is not an old directory this Server moved the Stack out of, so it is not removed", r.in.Source)
	}
	info, err := os.Lstat(r.in.Source)
	if errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(out, "%s is already gone.\n", r.in.Source)
		return r.saveRecords(slices.Delete(list, i, i+1))
	}
	if err != nil {
		return err
	}
	base := r.base
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	switch {
	case !info.IsDir():
		return fmt.Errorf("%s is no longer a directory, so it is not removed", r.in.Source)
	case under(base, r.real) || under(r.real, base) || strings.Count(filepath.ToSlash(r.real), "/") < 2:
		return fmt.Errorf("%s is not removed: it is part of the Server's own directories", r.in.Source)
	}
	if empty, err := emptyOrMissing(list[i].To); err != nil || empty {
		return fmt.Errorf("The new directory %s is missing or empty, so the old one is kept", list[i].To)
	}
	env := relocateEnv(r.env.Endpoint)
	all, err := m.engineContainers(ctx, env)
	if err != nil {
		return err
	}
	for _, c := range all {
		if r.inSource(path.Clean(c.Config.Labels["com.docker.compose.project.working_dir"])) {
			return fmt.Errorf("The container %s still runs from %s, so it is not removed", c.name(), r.in.Source)
		}
		for _, mount := range c.Mounts {
			if mount.Type == "bind" && r.inSource(mount.Source) {
				return fmt.Errorf("The container %s still mounts %s, so %s is not removed", c.name(), mount.Source, r.in.Source)
			}
		}
	}
	if name, err := m.volumeInside(ctx, env, r); err != nil {
		return err
	} else if name != "" {
		return fmt.Errorf("The volume %s keeps its data in %s, so it is not removed", name, r.in.Source)
	}
	size, err := measureTree(ctx, r.real, false)
	if err != nil {
		return err
	}
	if len(size.Mounted) > 0 {
		return fmt.Errorf("Another file system is mounted in %s (%s), so it is not removed. Unmount it first", r.in.Source, quoteSome(size.Mounted))
	}
	// Links in the new directory that name the old one would break.
	if links, err := linksInto(ctx, list[i].To, r); err != nil {
		return err
	} else if len(links) > 0 {
		return fmt.Errorf("Symbolic links in %s still point into %s (%s), so it is not removed", list[i].To, r.in.Source, quoteSome(links))
	}
	// Through its parent, so a link swapped in cannot lead elsewhere.
	parent, err := os.OpenRoot(filepath.Dir(r.real))
	if err != nil {
		return err
	}
	defer parent.Close()
	if err = parent.RemoveAll(filepath.Base(r.real)); err != nil {
		return fmt.Errorf("Could not remove all of %s: %w. The agent needs write access there (WMI_STACK_DIRS with ReadWritePaths=); or remove it on the Server yourself", r.in.Source, err)
	}
	fmt.Fprintf(out, "Removed %s (%d files, %s).\n", r.in.Source, size.Files, sizeText(size.Bytes))
	return r.saveRecords(slices.Delete(list, i, i+1))
}

// linksInto lists symbolic links below dir that name the old directory.
func linksInto(ctx context.Context, dir string, r relocation) ([]string, error) {
	out := []string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		if target, err := os.Readlink(p); err == nil && filepath.IsAbs(target) && r.inSource(filepath.Clean(target)) {
			rel, _ := filepath.Rel(dir, p)
			note(&out, rel)
		}
		return nil
	})
	return out, err
}

// volumeInside names a volume whose driver binds a path in the old
// directory.
func (m *Module) volumeInside(ctx context.Context, env []string, r relocation) (string, error) {
	names, err := m.docker(ctx, os.TempDir(), env, nil, "volume", "ls", "--quiet")
	if err != nil {
		return "", fmt.Errorf("Could not list the Server's volumes: %w", err)
	}
	list := strings.Fields(string(names))
	if len(list) == 0 {
		return "", nil
	}
	raw, err := m.docker(ctx, os.TempDir(), env, nil, append([]string{"volume", "inspect"}, list...)...)
	if err != nil {
		return "", fmt.Errorf("Could not inspect the Server's volumes: %w", err)
	}
	var volumes []struct {
		Name    string
		Options map[string]string
	}
	if err = json.Unmarshal(raw, &volumes); err != nil {
		return "", err
	}
	for _, v := range volumes {
		if device := v.Options["device"]; strings.HasPrefix(device, "/") && r.inSource(path.Clean(device)) {
			return v.Name, nil
		}
	}
	return "", nil
}
