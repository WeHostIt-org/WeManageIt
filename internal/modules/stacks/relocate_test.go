package stacks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/environments"
)

// fakeEngine is a Docker engine kept in a file: its containers, what
// Compose was asked for and what should fail.
type fakeEngine struct {
	Containers []fakeContainer
	Volumes    []map[string]any
	Log        []string
	// FailUp fails the next "compose up"; Crash leaves its containers exited.
	FailUp, Crash bool
	Made          int
}

type fakeContainer struct {
	Id, Name string
	State    struct {
		Status  string
		Running bool
	}
	Config struct{ Labels map[string]string }
	Mounts []fakeMount
}

type fakeMount struct{ Type, Name, Source string }

// TestRelocateEngineHelper is the docker command of a fakeEngine.
func TestRelocateEngineHelper(t *testing.T) {
	i := slices.IndexFunc(os.Args, func(a string) bool { return strings.HasPrefix(a, "--wmi-engine=") })
	if i < 0 {
		return
	}
	file, args := strings.TrimPrefix(os.Args[i], "--wmi-engine="), os.Args[i+1:]
	e := readEngine(file)
	e.Log = append(e.Log, strings.Join(args, " "))
	code := 0
	switch {
	case args[0] == "ps":
		for _, c := range e.Containers {
			fmt.Println(c.Id)
		}
	case args[0] == "inspect":
		_ = json.NewEncoder(os.Stdout).Encode(e.Containers)
	case args[0] == "volume" && args[1] == "ls":
		for _, v := range e.Volumes {
			fmt.Println(v["Name"])
		}
	case args[0] == "volume":
		_ = json.NewEncoder(os.Stdout).Encode(e.Volumes)
	case args[0] == "start":
		for n := range e.Containers {
			if e.Containers[n].Id == args[1] {
				e.Containers[n].run(true)
			}
		}
	case args[0] == "compose" && slices.Contains(args, "stop"):
		for n := range e.Containers {
			if e.Containers[n].Config.Labels["com.docker.compose.project"] == "shop" {
				e.Containers[n].run(false)
			}
		}
	case args[0] == "compose" && slices.Contains(args, "up"):
		if e.FailUp {
			e.FailUp = false
			fmt.Println("no such image")
			code = 1
			break
		}
		dir, _ := os.Getwd()
		if n := slices.Index(args, "--project-directory"); n >= 0 {
			dir = args[n+1]
		}
		for n := range e.Containers {
			c := &e.Containers[n]
			old := c.Config.Labels["com.docker.compose.project.working_dir"]
			if c.Config.Labels["com.docker.compose.project"] != "shop" {
				continue
			}
			e.Made++
			c.Id = fmt.Sprintf("new%d", e.Made)
			c.Config.Labels["com.docker.compose.project.working_dir"] = dir
			for m := range c.Mounts {
				c.Mounts[m].Source = strings.Replace(c.Mounts[m].Source, old, dir, 1)
			}
			c.run(!slices.Contains(args, "--no-start") && !e.Crash)
		}
		e.Crash = false
	}
	e.write(file)
	os.Exit(code)
}

func (c *fakeContainer) run(on bool) {
	c.State.Running, c.State.Status = on, "exited"
	if on {
		c.State.Status = "running"
	}
}

func readEngine(file string) fakeEngine {
	var e fakeEngine
	b, _ := os.ReadFile(file)
	_ = json.Unmarshal(b, &e)
	return e
}

func (e fakeEngine) write(file string) {
	b, _ := json.Marshal(e)
	_ = os.WriteFile(file, b, 0600)
}

// relocateFixture is an adopted Stack of host files: its directory, the
// engine its containers run on and the module that moves it.
type relocateFixture struct {
	t                      *testing.T
	m                      *Module
	source, projects, file string
	req                    agentprotocol.RelocateRequest
}

const shopCompose = `services:
  web:
    image: nginx
    volumes: ["./data:/data", "/srv/media:/media", "cache:/cache"]
volumes: {cache: {}}
`

func shopContainer(id, dir string) fakeContainer {
	var c fakeContainer
	c.Id, c.Name = id, "/shop-web-1"
	c.Config.Labels = map[string]string{"com.docker.compose.project": "shop", "com.docker.compose.service": "web", "com.docker.compose.project.working_dir": dir, "com.docker.compose.project.config_files": dir + "/compose.yaml"}
	c.Mounts = []fakeMount{{"bind", "", dir + "/data"}, {"bind", "", "/srv/media"}, {"volume", "shop_cache", "/var/lib/docker/volumes/shop_cache/_data"}}
	c.run(true)
	return c
}

func newRelocateFixture(t *testing.T) *relocateFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("working directories are Linux paths")
	}
	settle, wait, poll := relocateSettle, relocateWait, relocatePoll
	relocateSettle, relocateWait, relocatePoll = 20*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { relocateSettle, relocateWait, relocatePoll = settle, wait, poll })
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &relocateFixture{t: t, source: filepath.Join(root, "other", "stacks", "shop"), projects: filepath.Join(root, "projects"), file: filepath.Join(root, "engine.json")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(f.source, "data", "private"), 0755))
	must(os.WriteFile(filepath.Join(f.source, "compose.yaml"), []byte(shopCompose), 0644))
	must(os.WriteFile(filepath.Join(f.source, ".env"), []byte("TAG=1\n"), 0600))
	must(os.WriteFile(filepath.Join(f.source, "data", "run.sh"), []byte("#!/bin/sh\n"), 0600))
	must(os.Chmod(filepath.Join(f.source, "data", "run.sh"), 0750|os.ModeSetgid))
	must(os.WriteFile(filepath.Join(f.source, "data", "private", "db"), []byte(strings.Repeat("x", 5000)), 0600))
	must(os.Link(filepath.Join(f.source, "data", "private", "db"), filepath.Join(f.source, "data", "same")))
	must(os.Symlink("private/db", filepath.Join(f.source, "data", "current")))
	if os.Getuid() == 0 {
		must(os.Chown(filepath.Join(f.source, "data", "private", "db"), 999, 998))
	}
	must(os.Chmod(filepath.Join(f.source, "data", "private"), 0700))
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	must(os.Chtimes(filepath.Join(f.source, "data", "private", "db"), old, old))
	must(os.Chtimes(filepath.Join(f.source, "data", "private"), old, old))
	fakeEngine{Containers: []fakeContainer{shopContainer("c1", f.source)}}.write(f.file)
	f.m = &Module{ProjectsDir: f.projects, command: func(ctx context.Context, _ string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestRelocateEngineHelper", "--", "--wmi-engine=" + f.file}, args...)...)
	}}
	options, _ := json.Marshal(ExecutionOptions{Configuration: f.config()})
	f.req = agentprotocol.RelocateRequest{Run: "run-1", Project: "shop", Source: f.source, Options: options}
	return f
}

func (f *relocateFixture) config() Configuration {
	return Configuration{Source: "host", HostFiles: []string{f.source + "/compose.yaml"}, WorkingDirectory: f.source}
}

func (f *relocateFixture) env() environments.Environment {
	return environments.Environment{Endpoint: "unix:///var/run/docker.sock"}
}

func (f *relocateFixture) run(op string) (agentprotocol.RelocatePreview, string, error) {
	var out strings.Builder
	p, err := f.m.Relocate(context.Background(), op, f.req, f.env(), &out)
	if p == nil {
		p = &agentprotocol.RelocatePreview{}
	}
	return *p, out.String(), err
}

func (f *relocateFixture) preview() agentprotocol.RelocatePreview {
	f.t.Helper()
	p, _, err := f.run(agentprotocol.RelocatePreviewOp)
	if err != nil {
		f.t.Fatal(err)
	}
	f.req.Containers, f.req.ComposeFiles, f.req.EnvFiles = p.Containers, p.ComposeFiles, p.EnvFiles
	return p
}

func (f *relocateFixture) change(edit func(*fakeEngine)) {
	e := readEngine(f.file)
	edit(&e)
	e.write(f.file)
}

// deploy starts the Stack from the new directory, as Core has it do.
func (f *relocateFixture) deploy(action string) error {
	dest := filepath.Join(f.projects, "shop")
	options, _ := json.Marshal(ExecutionOptions{Configuration: placedAt(f.config(), f.source, dest), RelocatedFrom: f.source})
	return f.m.ExecuteBundle(context.Background(), action, "shop", "", options, f.env(), nil, io.Discard)
}

func blocked(p agentprotocol.RelocatePreview, text string) bool {
	return slices.ContainsFunc(p.Blockers, func(b string) bool { return strings.Contains(b, text) })
}

func TestRelocatePreview(t *testing.T) {
	f := newRelocateFixture(t)
	p := f.preview()
	if len(p.Blockers) != 0 || p.Destination != filepath.Join(f.projects, "shop") || p.FreeBytes <= 0 || p.DowntimeSeconds < 1 {
		t.Fatalf("%+v", p)
	}
	// The hard link is counted once.
	if want := int64(len(shopCompose) + 6 + 10 + 5000); p.SizeBytes != want || p.Files != 6 {
		t.Fatalf("%d bytes in %d files, want %d", p.SizeBytes, p.Files, want)
	}
	if len(p.Containers) != 1 || !p.Containers[0].Running || p.Containers[0].Service != "web" {
		t.Fatalf("%+v", p.Containers)
	}
	if len(p.Moves) != 1 || p.Moves[0].Source != f.source+"/data" {
		t.Fatalf("moves %+v", p.Moves)
	}
	stays := fmt.Sprint(p.Stays)
	if len(p.Stays) != 2 || !strings.Contains(stays, "/srv/media") || !strings.Contains(stays, "volume cache") {
		t.Fatalf("stays %s", stays)
	}
	if _, err := os.Stat(f.projects); err == nil {
		t.Fatal("the preview wrote the projects directory")
	}
	for _, l := range readEngine(f.file).Log {
		if strings.HasPrefix(l, "compose") || strings.HasPrefix(l, "start") {
			t.Fatalf("the preview ran %s", l)
		}
	}
}

func TestRelocateBlockers(t *testing.T) {
	for name, c := range map[string]struct {
		edit func(f *relocateFixture)
		want string
	}{
		"no projects directory": {func(f *relocateFixture) { f.m.ProjectsDir = "" }, "no projects directory"},
		"destination in use": {func(f *relocateFixture) {
			_ = os.MkdirAll(filepath.Join(f.projects, "shop"), 0755)
			_ = os.WriteFile(filepath.Join(f.projects, "shop", "x"), nil, 0644)
		}, "is not empty"},
		"missing": {func(f *relocateFixture) { _ = os.Rename(f.source, f.source+"-gone") }, "cannot be read"},
		"another project": {func(f *relocateFixture) {
			f.change(func(e *fakeEngine) {
				o := shopContainer("o1", f.source)
				o.Name, o.Config.Labels["com.docker.compose.project"] = "/other", "other"
				e.Containers = append(e.Containers, o)
			})
		}, "other, which is not part of this Stack"},
		"absolute mount inside": {func(f *relocateFixture) {
			_ = os.WriteFile(f.source+"/compose.yaml", []byte("services: {web: {image: a, volumes: ['"+f.source+"/data:/data']}}"), 0644)
		}, "by its absolute path"},
		"relative mount outside": {func(f *relocateFixture) {
			_ = os.WriteFile(f.source+"/compose.yaml", []byte("services: {web: {image: a, volumes: ['../shared:/data']}}"), 0644)
		}, "outside the Stack's directory"},
		"not its directory": {func(f *relocateFixture) {
			f.change(func(e *fakeEngine) {
				e.Containers[0].Config.Labels["com.docker.compose.project.working_dir"] = "/elsewhere/shop"
			})
		}, "do not run from"},
		"restricted agent": {func(f *relocateFixture) { f.m.ConfineFiles = true }, "-docker-restricted"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRelocateFixture(t)
			c.edit(f)
			if p := f.preview(); !blocked(p, c.want) {
				t.Fatalf("no blocker %q in %q", c.want, p.Blockers)
			}
			if _, _, err := f.run(agentprotocol.RelocateCopyOp); err == nil {
				t.Fatal("copied anyway")
			}
			if !readEngine(f.file).Containers[0].State.Running {
				t.Fatal("the Stack was stopped")
			}
		})
	}
}

func TestRelocateNoSpace(t *testing.T) {
	f := newRelocateFixture(t)
	// A sparse file larger than any test machine's disk.
	big, err := os.Create(filepath.Join(f.source, "data", "big"))
	if err != nil {
		t.Fatal(err)
	}
	err = big.Truncate(8 << 40)
	big.Close()
	if err != nil {
		t.Skip("no sparse files of this size here")
	}
	if p := f.preview(); p.FreeBytes < 8<<40 && !blocked(p, "Not enough space") {
		t.Fatalf("%d free: %q", p.FreeBytes, p.Blockers)
	}
}

func TestRelocateUnreadable(t *testing.T) {
	f := newRelocateFixture(t)
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	_ = os.Chmod(filepath.Join(f.source, ".env"), 0)
	if p := f.preview(); !blocked(p, "cannot be read on this Server: .env") {
		t.Fatalf("%q", p.Blockers)
	}
}

func TestRelocateMove(t *testing.T) {
	f := newRelocateFixture(t)
	f.req.Checksums = true
	f.preview()
	if _, out, err := f.run(agentprotocol.RelocateCopyOp); err != nil || !strings.Contains(out, "verified by checksums") {
		t.Fatal(err, out)
	}
	if err := f.deploy("deploy"); err != nil {
		t.Fatal(err)
	}
	if _, out, err := f.run(agentprotocol.RelocateCheckOp); err != nil {
		t.Fatal(err, out)
	}
	dest := filepath.Join(f.projects, "shop")
	e := readEngine(f.file)
	if c := e.Containers[0]; !c.State.Running || c.Mounts[0].Source != dest+"/data" || c.Mounts[1].Source != "/srv/media" {
		t.Fatalf("%+v", c)
	}
	if !strings.Contains(strings.Join(e.Log, "\n"), "up --force-recreate") {
		t.Fatalf("not recreated: %q", e.Log)
	}
	// Everything about each file is the same in the copy.
	for _, rel := range []string{".", ".env", "compose.yaml", "data", "data/run.sh", "data/private", "data/private/db", "data/current"} {
		a, err1 := os.Lstat(filepath.Join(f.source, rel))
		b, err2 := os.Lstat(filepath.Join(dest, rel))
		if err1 != nil || err2 != nil || a.Mode() != b.Mode() || !a.ModTime().Equal(b.ModTime()) || !sameOwner(a, b) {
			t.Errorf("%s: %v %v %v %v", rel, a, b, err1, err2)
		}
	}
	if link, _ := os.Readlink(dest + "/data/current"); link != "private/db" {
		t.Fatalf("link to %q", link)
	}
	a, _ := os.Stat(dest + "/data/private/db")
	b, _ := os.Stat(dest + "/data/same")
	if !os.SameFile(a, b) {
		t.Fatal("the hard link became two files")
	}
	if entries, _ := os.ReadDir(filepath.Join(f.projects, relocateDir, "copying")); len(entries) != 0 {
		t.Fatalf("left %v", entries)
	}
	// The project runs from the projects directory without WMI_STACK_DIRS.
	if _, err := allowedHostDirectory(dest, f.m.RunDirs(dest)); err != nil {
		t.Fatal(err)
	}
	if _, err := allowedHostDirectory(f.source, f.m.RunDirs(f.source)); err == nil {
		t.Fatal("the old directory is allowed")
	}
}

func TestRelocateKeepStopped(t *testing.T) {
	f := newRelocateFixture(t)
	f.req.Stopped = true
	f.preview()
	if _, out, err := f.run(agentprotocol.RelocateCopyOp); err != nil {
		t.Fatal(err, out)
	}
	if err := f.deploy("create"); err != nil {
		t.Fatal(err)
	}
	if _, out, err := f.run(agentprotocol.RelocateCheckOp); err != nil || !strings.Contains(out, "left stopped") {
		t.Fatal(err, out)
	}
	if readEngine(f.file).Containers[0].State.Running {
		t.Fatal("started")
	}
}

// A copy that fails after the Stack stopped starts the same containers
// again and leaves nothing in the new directory.
func TestRelocateCopyFails(t *testing.T) {
	f := newRelocateFixture(t)
	f.preview()
	_ = os.MkdirAll(filepath.Join(f.projects, relocateDir), 0700)
	_ = os.WriteFile(filepath.Join(f.projects, relocateDir, "copying"), nil, 0600)
	_, _, err := f.run(agentprotocol.RelocateCopyOp)
	if err == nil || !strings.Contains(err.Error(), "was started again from it") {
		t.Fatal(err)
	}
	e := readEngine(f.file)
	if c := e.Containers[0]; !c.State.Running || c.Id != "c1" || !strings.Contains(strings.Join(e.Log, "\n"), "stop") {
		t.Fatalf("%+v %q", c, e.Log)
	}
	if ok, _ := emptyOrMissing(filepath.Join(f.projects, "shop")); !ok {
		t.Fatal("left a partial copy in place")
	}
	if _, err := os.Stat(f.source + "/data/private/db"); err != nil {
		t.Fatal(err)
	}
}

func TestRelocateStartFails(t *testing.T) {
	for name, edit := range map[string]func(*fakeEngine){"up fails": func(e *fakeEngine) { e.FailUp = true }, "exits": func(e *fakeEngine) { e.Crash = true }} {
		t.Run(name, func(t *testing.T) {
			f := newRelocateFixture(t)
			f.preview()
			if _, out, err := f.run(agentprotocol.RelocateCopyOp); err != nil {
				t.Fatal(err, out)
			}
			f.change(edit)
			err := f.deploy("deploy")
			if err == nil {
				_, _, err = f.run(agentprotocol.RelocateCheckOp)
			}
			if err == nil {
				t.Fatal("it came up")
			}
			if _, out, err := f.run(agentprotocol.RelocateRestoreOp); err != nil || !strings.Contains(out, "started again from "+f.source) {
				t.Fatal(err, out)
			}
			c := readEngine(f.file).Containers[0]
			if !c.State.Running || c.Config.Labels["com.docker.compose.project.working_dir"] != f.source || c.Mounts[0].Source != f.source+"/data" {
				t.Fatalf("%+v", c)
			}
			// The copy is set aside, so the move can be tried again.
			if aside, _ := os.ReadDir(filepath.Join(f.projects, relocateDir, "set-aside")); len(aside) != 1 {
				t.Fatalf("set aside %v", aside)
			}
			if p := f.preview(); len(p.Blockers) != 0 {
				t.Fatalf("%q", p.Blockers)
			}
			// Restoring twice changes nothing.
			if _, out, err := f.run(agentprotocol.RelocateRestoreOp); err != nil {
				t.Fatal(err, out)
			}
		})
	}
}

// Core asks to restore when it lost track of a copy: one still running
// here ends first.
func TestRelocateRestoreEndsCopy(t *testing.T) {
	f := newRelocateFixture(t)
	f.preview()
	copying := &relocateRunning{done: make(chan struct{})}
	copying.cancel = func() { close(copying.done) }
	relocateCopies.Store(f.req.Run, copying)
	defer relocateCopies.Delete(f.req.Run)
	if _, _, err := f.run(agentprotocol.RelocateCopyOp); err == nil || !strings.Contains(err.Error(), "already being copied") {
		t.Fatal(err)
	}
	if _, out, err := f.run(agentprotocol.RelocateRestoreOp); err != nil {
		t.Fatal(err, out)
	}
	select {
	case <-copying.done:
	default:
		t.Fatal("the copy went on")
	}
}

func TestRelocateRemoveOldDirectory(t *testing.T) {
	f := newRelocateFixture(t)
	refused := func(want string) {
		t.Helper()
		if _, _, err := f.run(agentprotocol.RelocateRemoveOp); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q: %v", want, err)
		}
		if _, err := os.Stat(f.source + "/data/private/db"); err != nil {
			t.Fatal("files were removed")
		}
	}
	refused("is not an old directory")
	f.preview()
	if _, out, err := f.run(agentprotocol.RelocateCopyOp); err != nil {
		t.Fatal(err, out)
	}
	refused("still runs from")
	if err := f.deploy("deploy"); err != nil {
		t.Fatal(err)
	}
	// Only the recorded path, not one around it.
	source := f.source
	for _, dir := range []string{filepath.Dir(source), source + "/data", f.projects, "/nowhere/shop", "/"} {
		f.req.Source = dir
		if _, _, err := f.run(agentprotocol.RelocateRemoveOp); err == nil {
			t.Fatalf("%s removed", dir)
		}
	}
	f.req.Source = source
	f.change(func(e *fakeEngine) {
		o := shopContainer("o1", "/elsewhere")
		o.Name, o.Config.Labels["com.docker.compose.project"] = "/other", "other"
		o.Mounts = []fakeMount{{"bind", "", source + "/data"}}
		e.Containers = append(e.Containers, o)
	})
	refused("other still mounts")
	f.change(func(e *fakeEngine) {
		e.Containers = e.Containers[:1]
		e.Volumes = []map[string]any{{"Name": "local", "Options": map[string]string{"device": source + "/data"}}}
	})
	refused("The volume local keeps its data")
	f.change(func(e *fakeEngine) { e.Volumes = nil })
	back := filepath.Join(f.projects, "shop", "back")
	if err := os.Symlink(source+"/data", back); err != nil {
		t.Fatal(err)
	}
	refused("Symbolic links")
	_ = os.Remove(back)
	// A path swapped for a symbolic link is not followed.
	_ = os.Rename(source, source+"-real")
	_ = os.Symlink(source+"-real", source)
	refused("no longer a directory")
	_ = os.Remove(source)
	_ = os.Rename(source+"-real", source)
	if _, out, err := f.run(agentprotocol.RelocateRemoveOp); err != nil || !strings.Contains(out, "Removed "+source) {
		t.Fatal(err, out)
	}
	if _, err := os.Stat(source); err == nil {
		t.Fatal("still there")
	}
	if _, err := os.Stat(filepath.Join(f.projects, "shop", "data", "private", "db")); err != nil {
		t.Fatal(err)
	}
}

func TestRelocatePlacedAt(t *testing.T) {
	c := placedAt(Configuration{Source: "host", WorkingDirectory: "/x/shop", HostFiles: []string{"/x/shop/a.yaml", "/x/shop2/b.yaml"}, HostEnvFiles: []string{"/x/shop/.env"}}, "/x/shop", "/p/shop")
	if c.WorkingDirectory != "/p/shop" || strings.Join(append(c.HostFiles, c.HostEnvFiles...), " ") != "/p/shop/a.yaml /x/shop2/b.yaml /p/shop/.env" {
		t.Fatalf("%+v", c)
	}
	if c = placedAt(Configuration{Source: "git", WorkingDirectory: "/x/shop"}, "/x/shop", "/p/shop"); c.WorkingDirectory != "" {
		t.Fatalf("%+v", c)
	}
}
