package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

type filesFixture struct {
	t   *testing.T
	c   *Client
	dir string
}

func newFilesFixture(t *testing.T) *filesFixture {
	dir := filepath.Join(t.TempDir(), "files")
	return &filesFixture{t, &Client{config: Config{SecretFiles: dir}, secretMemory: func(string) error { return nil }}, dir}
}

func (f *filesFixture) do(action string, in agentprotocol.SecretFiles) (agentprotocol.SecretFilesState, error) {
	f.t.Helper()
	body, _ := json.Marshal(in)
	return f.c.secretFiles(context.Background(), agentprotocol.Task{Kind: agentprotocol.SecretFilesTask, Action: action, Body: body})
}

func (f *filesFixture) read(p string) string {
	b, _ := os.ReadFile(filepath.Join(f.dir, filepath.FromSlash(p)))
	return string(b)
}

func secretFile(p, content string) agentprotocol.SecretFile {
	return agentprotocol.SecretFile{Path: p, Mode: 0o600, UID: max(os.Geteuid(), 0), GID: max(os.Getegid(), 0), Content: []byte(content)}
}

func TestSecretFilesSync(t *testing.T) {
	f := newFilesFixture(t)
	in := agentprotocol.SecretFiles{Name: "app", Files: []agentprotocol.SecretFile{secretFile("app.conf", "one"), secretFile("tls/key.pem", "two")}}
	state, err := f.do("sync", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Folders) != 1 || state.Folders[0].Digest != agentprotocol.Digest(in.Files) {
		t.Fatalf("%+v", state)
	}
	if f.read("app/app.conf") != "one" || f.read("app/tls/key.pem") != "two" {
		t.Fatal("the files are not there")
	}
	raw, _ := json.Marshal(state)
	if strings.Contains(string(raw), "two") || strings.Contains(f.read("app/"+agentprotocol.SecretFilesMeta), "dHdv") {
		t.Fatal("an answer or the record holds a value")
	}
	// A change is seen; so is a file somebody added.
	if err := os.WriteFile(filepath.Join(f.dir, "app", "app.conf"), []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if state, _ = f.do("status", agentprotocol.SecretFiles{}); state.Folders[0].Digest == agentprotocol.Digest(in.Files) {
		t.Fatal("an edit was not noticed")
	}
	// What is no longer assigned goes, a folder becomes a file, and the
	// folder a container mounts stays the same one.
	before, _ := os.Stat(filepath.Join(f.dir, "app"))
	in.Files = []agentprotocol.SecretFile{secretFile("tls", "three")}
	if state, err = f.do("sync", in); err != nil || state.Folders[0].Digest != agentprotocol.Digest(in.Files) {
		t.Fatal(err, state)
	}
	after, _ := os.Stat(filepath.Join(f.dir, "app"))
	if f.read("app/tls") != "three" || f.read("app/app.conf") != "" || !os.SameFile(before, after) {
		t.Fatal("the folder was not brought to what was sent")
	}
	if state, err = f.do("remove", agentprotocol.SecretFiles{Name: "app"}); err != nil || len(state.Folders) != 0 {
		t.Fatal(err, state)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "app")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("the folder is still there")
	}
}

// TestSecretFilesRefuse: a refused delivery changes nothing at all.
func TestSecretFilesRefuse(t *testing.T) {
	f := newFilesFixture(t)
	good := agentprotocol.SecretFiles{Name: "app", Files: []agentprotocol.SecretFile{secretFile("a", "kept")}}
	if _, err := f.do("sync", good); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", agentprotocol.MaxSecretFile)
	many := []agentprotocol.SecretFile{}
	for _, n := range []string{"b", "c", "d", "e", "f"} {
		many = append(many, secretFile(n, big))
	}
	mode := secretFile("b", "x")
	mode.Mode = 0o4755
	app := func(list ...agentprotocol.SecretFile) agentprotocol.SecretFiles {
		return agentprotocol.SecretFiles{Name: "app", Files: list}
	}
	for name, in := range map[string]agentprotocol.SecretFiles{
		"up":          app(secretFile("a", "new"), secretFile("../../evil", "x")),
		"inside up":   app(secretFile("x/../../evil", "x")),
		"absolute":    app(secretFile("/etc/passwd", "x")),
		"backslash":   app(secretFile(`..\evil`, "x")),
		"drive":       app(secretFile(`C:evil`, "x")),
		"our record":  app(secretFile(agentprotocol.SecretFilesMeta, "x")),
		"twice":       app(secretFile("b", "x"), secretFile("b", "y")),
		"file+folder": app(secretFile("b", "x"), secretFile("b/c", "y")),
		"folder":      {Name: "../app", Files: []agentprotocol.SecretFile{secretFile("a", "x")}},
		"no folder":   {Name: "", Files: []agentprotocol.SecretFile{secretFile("a", "x")}},
		"large":       app(secretFile("b", big+"x")),
		"large all":   app(many...),
		"setuid":      app(mode),
		"none":        app(),
	} {
		if _, err := f.do("sync", in); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for _, name := range []string{"", ".", "..", "../x", "a/b", "/"} {
		if _, err := f.do("remove", agentprotocol.SecretFiles{Name: name}); err == nil {
			t.Errorf("removing %q was accepted", name)
		}
	}
	if f.read("app/a") != "kept" {
		t.Fatal("a refused delivery changed a file")
	}
	if list, _ := os.ReadDir(filepath.Join(f.dir, "app")); len(list) != 2 {
		t.Fatalf("something is left over: %v", list)
	}
}

// TestSecretFilesLinks: links planted by whoever can write in the folder
// lead the agent nowhere else.
func TestSecretFilesLinks(t *testing.T) {
	f := newFilesFixture(t)
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim")
	if err := os.WriteFile(victim, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.dir, "app"), 0o711); err != nil {
		t.Fatal(err)
	}
	link := func(to, at string) {
		t.Helper()
		if err := os.Symlink(to, filepath.Join(f.dir, at)); err != nil {
			t.Skip("this system lets nobody make links here")
		}
	}
	link(victim, "app/a")
	link(outside, "app/dir")
	link(outside, "elsewhere")
	in := agentprotocol.SecretFiles{Name: "app", Files: []agentprotocol.SecretFile{secretFile("a", "one"), secretFile("dir/victim", "two")}}
	if _, err := f.do("sync", in); err != nil {
		t.Fatal(err)
	}
	if f.read("app/a") != "one" || f.read("app/dir/victim") != "two" {
		t.Fatal("the links were not replaced")
	}
	in.Name = "elsewhere"
	if _, err := f.do("sync", in); err == nil {
		t.Fatal("a link was taken for the assignment's folder")
	}
	if _, err := f.do("remove", agentprotocol.SecretFiles{Name: "elsewhere"}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "untouched" {
		t.Fatal("a file outside was written")
	}
	if list, _ := os.ReadDir(outside); len(list) != 1 {
		t.Fatal("something was written outside")
	}
}

// TestSecretFilesMemoryOnly: without the option, or with a directory on a
// disk, nothing is written.
func TestSecretFilesMemoryOnly(t *testing.T) {
	f := newFilesFixture(t)
	in := agentprotocol.SecretFiles{Name: "app", Files: []agentprotocol.SecretFile{secretFile("a", "x")}}
	f.c.secretMemory = nil // The real check.
	if real := inMemory(filepath.Dir(f.dir)); real != nil {
		if _, err := f.do("sync", in); err == nil || f.read("app/a") != "" {
			t.Fatal("written to a disk")
		}
	} else if runtime.GOOS != "linux" {
		t.Fatal("only Linux has a check")
	}
	f.c.config.SecretFiles = ""
	if _, err := f.do("sync", in); err == nil || !strings.Contains(err.Error(), "-secret-files") {
		t.Fatal(err)
	}
}

// TestSecretFilesExpire: files go when Core was not heard for the time it
// set, and a status renews that time.
func TestSecretFilesExpire(t *testing.T) {
	f := newFilesFixture(t)
	sync := func(name string, hours int) {
		t.Helper()
		if _, err := f.do("sync", agentprotocol.SecretFiles{Name: name, KeepHours: hours, Files: []agentprotocol.SecretFile{secretFile("a", "x")}}); err != nil {
			t.Fatal(err)
		}
	}
	status := func(hours int) {
		t.Helper()
		if _, err := f.do("status", agentprotocol.SecretFiles{KeepHours: hours}); err != nil {
			t.Fatal(err)
		}
	}
	sync("short", 2)
	sync("long", 0)
	f.c.expireSecretFiles(time.Now().Add(time.Hour))
	if f.read("short/a") == "" {
		t.Fatal("removed too early")
	}
	status(5)
	f.c.expireSecretFiles(time.Now().Add(3 * time.Hour))
	if f.read("short/a") == "" {
		t.Fatal("a status did not renew the time")
	}
	status(0)
	f.c.expireSecretFiles(time.Now().Add(1000 * time.Hour))
	if f.read("short/a") == "" {
		t.Fatal("0 keeps them")
	}
	sync("short", 2)
	f.c.expireSecretFiles(time.Now().Add(3 * time.Hour))
	if f.read("short/a") != "" || f.read("long/a") == "" {
		t.Fatal("not exactly the expired folder was removed")
	}
}

// TestSecretFilesEnd: the end of an assignment holds without Core, and an
// agent that stops takes the files with it where Core asked for that.
func TestSecretFilesEnd(t *testing.T) {
	f := newFilesFixture(t)
	end := time.Now().Add(time.Hour)
	sync := func(name string, drop bool, ends map[string]time.Time) {
		t.Helper()
		if _, err := f.do("sync", agentprotocol.SecretFiles{Name: name, DropOnStop: drop, Ends: ends, Files: []agentprotocol.SecretFile{secretFile("a", "x"), secretFile("tls/key", "y")}}); err != nil {
			t.Fatal(err)
		}
	}
	sync("ends", false, map[string]time.Time{"ends": end})
	sync("stays", false, map[string]time.Time{"ends": end})
	f.c.expireSecretFiles(end.Add(-time.Minute))
	if f.read("ends/a") == "" {
		t.Fatal("removed too early")
	}
	f.c.expireSecretFiles(end)
	if f.read("ends/a") != "" || f.read("stays/a") == "" {
		t.Fatal("not exactly the ended assignment was removed")
	}
	// A status brings a new end for the same files.
	if _, err := f.do("status", agentprotocol.SecretFiles{Ends: map[string]time.Time{"stays": end}}); err != nil {
		t.Fatal(err)
	}
	f.c.expireSecretFiles(end)
	if f.read("stays/a") != "" {
		t.Fatal("an end told later does not hold")
	}

	sync("drops", true, nil)
	sync("stays", false, nil)
	before, _ := os.Stat(filepath.Join(f.dir, "drops"))
	f.c.dropSecretFiles(false)
	after, err := os.Stat(filepath.Join(f.dir, "drops"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("a container that mounts the folder would lose it", err)
	}
	if list, _ := os.ReadDir(filepath.Join(f.dir, "drops")); len(list) != 0 || f.read("stays/a") == "" {
		t.Fatal("not exactly the files that go with the agent were removed", list)
	}
	state, err := f.do("status", agentprotocol.SecretFiles{})
	if err != nil || len(state.Folders) != 1 || state.Folders[0].Name != "stays" {
		t.Fatal("an emptied folder looks like a changed one", err, state)
	}
	sync("drops", true, nil)
	if f.read("drops/tls/key") != "y" {
		t.Fatal("the files do not come back")
	}

	// Only the sensitive ones of a folder go, and that is no change
	// somebody made.
	some := agentprotocol.SecretFiles{Name: "some", Drop: map[string][]string{"some": {"tls/key"}, "stays": {"a", "tls/key"}}, Files: []agentprotocol.SecretFile{secretFile("a", "x"), secretFile("tls/key", "y")}}
	if _, err = f.do("sync", some); err != nil {
		t.Fatal(err)
	}
	if state, err = f.do("status", some); err != nil || len(state.Folders) != 3 {
		t.Fatal(err, state)
	}
	f.c.dropSecretFiles(false)
	if f.read("some/tls/key") != "" || f.read("some/a") != "x" || f.read("stays/a") != "" {
		t.Fatal("not exactly the sensitive files were removed")
	}
	if state, err = f.do("status", agentprotocol.SecretFiles{}); err != nil || len(state.Folders) != 1 || state.Folders[0].Name != "drops" {
		t.Fatal("a folder without its sensitive files looks like a changed one", err, state)
	}
	if _, err = f.do("sync", some); err != nil || f.read("some/tls/key") != "y" {
		t.Fatal("the sensitive files do not come back", err)
	}
	if state, _ = f.do("status", some); len(state.Folders) != 2 {
		t.Fatal(state)
	}
}

// TestSecretFilesStop: a delivery on its way when the agent stops writes
// nothing after the files were removed, one that is cancelled changes
// nothing, and what an agent that was killed left goes afterwards.
func TestSecretFilesStop(t *testing.T) {
	f := newFilesFixture(t)
	in := agentprotocol.SecretFiles{Name: "app", DropOnStop: true, Files: []agentprotocol.SecretFile{secretFile("a", "x"), secretFile("b", "y")}}
	if _, err := f.do("sync", in); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in.Files = []agentprotocol.SecretFile{secretFile("a", "z")}
	body, _ := json.Marshal(in)
	if _, err := f.c.secretFiles(ctx, agentprotocol.Task{Action: "sync", Body: body}); !errors.Is(err, context.Canceled) || f.read("app/a") != "x" || f.read("app/b") != "y" {
		t.Fatal("a cancelled delivery was written", err)
	}

	// The next agent starts after a crash, and takes files again.
	f.c.dropSecretFiles(false)
	if f.read("app/a") != "" {
		t.Fatal("what a killed agent left stayed")
	}
	if _, err := f.do("sync", in); err != nil || f.read("app/a") != "z" {
		t.Fatal("the files do not come back", err)
	}

	// Deliveries race the stop: whichever comes first, nothing is left.
	done := make(chan struct{})
	for range 8 {
		go func() { _, _ = f.do("sync", in); done <- struct{}{} }()
	}
	f.c.dropSecretFiles(true)
	for range 8 {
		<-done
	}
	for _, action := range []string{"sync", "status"} {
		if _, err := f.do(action, in); !errors.Is(err, errAgentStops) {
			t.Fatal(action, "after the stop:", err)
		}
	}
	if list, _ := os.ReadDir(filepath.Join(f.dir, "app")); len(list) != 0 {
		t.Fatal("written after the stop", list)
	}
}
