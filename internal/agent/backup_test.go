package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agentprotocol"
)

// TestBackupHelperProcess stands in for hooks and command sources.
func TestBackupHelperProcess(t *testing.T) {
	if os.Getenv("BACKUP_HELPER") != "1" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	switch args[0] {
	case "dump":
		fmt.Print("dump-contents\n")
		fmt.Fprintf(os.Stderr, "dumping with %s, restic password set: %v\n", os.Getenv("DB_PASSWORD"), os.Getenv("RESTIC_PASSWORD") != "")
	case "fail":
		fmt.Print("partial-data\n")
		os.Exit(3)
	case "write":
		os.WriteFile(args[1], []byte(os.Getenv("WMI_BACKUP_PHASE")+" "+os.Getenv("WMI_BACKUP_STATUS")), 0600)
	case "exit":
		code, _ := strconv.Atoi(args[1])
		os.Exit(code)
	case "check":
		// A recovery check: the restored file holds what it should.
		b, err := os.ReadFile(filepath.Join(os.Getenv("WMI_RESTORE_DIR"), filepath.FromSlash(args[1])))
		if err != nil || string(b) != args[2] {
			fmt.Printf("%s holds %q (%v)\n", args[1], b, err)
			os.Exit(1)
		}
		fmt.Printf("%s is intact in snapshot %s\n", args[1], os.Getenv("WMI_SNAPSHOT")[:8])
	}
	os.Exit(0)
}

// resticForTests finds restic 0.17 or later for backup tests.
func resticForTests(t *testing.T) string {
	t.Helper()
	name := os.Getenv("WMI_TEST_RESTIC")
	if name == "" {
		name = "restic"
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skip("restic required (set WMI_TEST_RESTIC)")
	}
	return p
}

// fakeVolumes serves Docker's volume list on a Unix socket.
func fakeVolumes(t *testing.T, socket string, volumes *[]dockerVolume) {
	t.Helper()
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Skip("Unix sockets unavailable: ", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/volumes" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"Volumes": *volumes})
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
}

// TestBackupRun backs up paths, volumes and a command's output with real
// restic to two repositories, one of which rejects the password, and checks
// hooks, redaction, exclusions, failures and what restic itself can read.
func TestBackupRun(t *testing.T) {
	restic := resticForTests(t)
	dir := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("app/config.yml", "setting: 1")
	write("app/cache/session.tmp", "temporary")
	write("app/sub/data.txt", "data")
	write("volumes/db/_data/table", "rows")
	write("volumes/logs/_data/app.log", "log")
	volumes := []dockerVolume{
		{Name: "db", Driver: "local", Mountpoint: filepath.Join(dir, "volumes", "db", "_data")},
		{Name: "logs", Driver: "local", Mountpoint: filepath.Join(dir, "volumes", "logs", "_data")},
		{Name: "elsewhere", Driver: "local", Mountpoint: filepath.Join(dir, "not-mounted")},
	}
	socket := filepath.Join(dir, "d.sock")
	fakeVolumes(t, socket, &volumes)
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: socket, Backups: true, BackupCommands: true, Restic: restic})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// A second repository already exists with another password.
	other := filepath.Join(dir, "repo-b")
	cmd := exec.Command(restic, "init", "--quiet")
	cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+other, "RESTIC_PASSWORD=another-password", "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restic init: %v %s", err, b)
	}
	good := filepath.Join(dir, "repo-a")
	helper := func(args ...string) (string, []string) {
		return os.Args[0], append([]string{"-test.run=^TestBackupHelperProcess$", "--"}, args...)
	}
	dumpCmd, dumpArgs := helper("dump")
	preCmd, preArgs := helper("write", filepath.Join(dir, "pre"))
	postCmd, postArgs := helper("write", filepath.Join(dir, "post"))
	spec := agentprotocol.Backup{
		Policy: "11111111-2222-4333-8444-555555555555", Name: "nightly", Host: "server-01",
		Sources: []agentprotocol.BackupSource{
			{Name: "files", Kind: "path", Paths: []string{filepath.Join(dir, "app"), filepath.Join(dir, "missing")}},
			{Name: "volumes", Kind: "volumes", Skip: []string{"logs"}},
			{Name: "database", Kind: "command", Command: dumpCmd, Args: dumpArgs, Filename: "database.sql"},
		},
		Excludes: []string{"*.tmp"},
		Hooks: []agentprotocol.BackupHook{
			{Name: "prepare", Phase: "pre", Command: preCmd, Args: preArgs, Timeout: 30, OnFailure: "fail"},
			{Name: "cleanup", Phase: "post", Command: postCmd, Args: postArgs, Timeout: 30, OnFailure: "fail"},
		},
		Env: map[string]string{"BACKUP_HELPER": "1", "DB_PASSWORD": "hunter2-secret"},
		Destinations: []agentprotocol.BackupDestination{
			{ID: "a", Name: "primary", Repository: good, Password: "repository-password"},
			{ID: "b", Name: "offsite", Repository: other, Password: "repository-password"},
		},
	}
	run := func(spec agentprotocol.Backup, action string) (string, agentprotocol.BackupResult) {
		t.Helper()
		body, _ := json.Marshal(spec)
		var out bytes.Buffer
		if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &out, http.Header{}); err != nil {
			t.Fatal(err)
		}
		text, line, _ := strings.Cut(out.String(), agentprotocol.BackupResultMarker)
		var result agentprotocol.BackupResult
		if action == "run" && json.Unmarshal([]byte(line), &result) != nil {
			t.Fatalf("no result line:\n%s", out.String())
		}
		if action == "resolve" {
			return out.String(), result
		}
		return text, result
	}

	// Resolving reports every path and volume, protected or not.
	raw, _ := run(spec, "resolve")
	var items []agentprotocol.BackupItem
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		t.Fatal(err)
	}
	state := map[string]string{}
	for _, item := range items {
		state[item.Kind+" "+filepath.Base(item.Target)] = fmt.Sprint(item.Protected) + " " + item.Reason
	}
	for key, want := range map[string]string{
		"path app": "true ", "path missing": "false Not found", "volume db": "true ", "volume logs": "false Left out",
		"volume elsewhere": "false Its data at", "command database.sql": "true ",
	} {
		if !strings.HasPrefix(state[key], want) {
			t.Fatalf("%s: %q, want %q (%v)", key, state[key], want, state)
		}
	}

	output, result := run(spec, "run")
	if result.Status != "partial" || len(result.Destinations) != 2 {
		t.Fatalf("result %+v\n%s", result, output)
	}
	primary, offsite := result.Destinations[0], result.Destinations[1]
	if primary.Status != "succeeded" || !primary.Initialized || len(primary.Snapshots) != 3 {
		t.Fatalf("primary %+v\n%s", primary, output)
	}
	if offsite.Status != "failed" || offsite.Error != "The repository password is wrong" {
		t.Fatalf("offsite %+v", offsite)
	}
	for _, want := range []string{"skipped    path " + filepath.Join(dir, "missing"), "left out   volume logs", "Initialized a new repository for primary", "dumping with [redacted], restic password set: false", "Running the post hook cleanup"} {
		if !strings.Contains(output, want) {
			t.Fatalf("output lacks %q:\n%s", want, output)
		}
	}
	if strings.Contains(output, "hunter2-secret") || strings.Contains(output, "repository-password") {
		t.Fatalf("secret in output:\n%s", output)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pre")); string(b) != "pre " {
		t.Fatalf("pre hook wrote %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "post")); string(b) != "post partial" {
		t.Fatalf("post hook wrote %q", b)
	}

	// restic alone can list and read what was saved.
	resticRun := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(restic, args...)
		cmd.Env = append(os.Environ(), "RESTIC_REPOSITORY="+good, "RESTIC_PASSWORD=repository-password", "RESTIC_CACHE_DIR="+filepath.Join(dir, "cache"))
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("restic %v: %v", args, err)
		}
		return string(b)
	}
	var snapshots []struct {
		Tags     []string
		Hostname string
		Paths    []string
	}
	json.Unmarshal([]byte(resticRun("snapshots", "--json")), &snapshots)
	if len(snapshots) != 3 {
		t.Fatalf("snapshots %+v", snapshots)
	}
	for _, s := range snapshots {
		if s.Hostname != "server-01" || !slices.Contains(s.Tags, "wmi:policy:"+spec.Policy) {
			t.Fatalf("snapshot %+v", s)
		}
	}
	if got := resticRun("dump", "--tag", "wmi:source:database", "latest", "/database.sql"); got != "dump-contents\n" {
		t.Fatalf("dump %q", got)
	}
	listed := resticRun("ls", "--tag", "wmi:source:files", "latest")
	if !strings.Contains(listed, "data.txt") || strings.Contains(listed, "session.tmp") {
		t.Fatalf("files snapshot:\n%s", listed)
	}
	if listed = resticRun("ls", "--tag", "wmi:volume:db", "latest"); !strings.Contains(listed, "table") {
		t.Fatalf("volume snapshot:\n%s", listed)
	}

	// A failing command saves nothing; the other sources still succeed.
	failCmd, failArgs := helper("fail")
	spec.Sources = []agentprotocol.BackupSource{{Name: "files", Kind: "path", Paths: []string{filepath.Join(dir, "app")}}, {Name: "database", Kind: "command", Command: failCmd, Args: failArgs, Filename: "database.sql"}}
	spec.Destinations = spec.Destinations[:1]
	output, result = run(spec, "run")
	if result.Status != "partial" || result.Destinations[0].Status != "partial" || result.Destinations[0].Snapshots[1].Error != "The command exited with status 3; nothing was saved" {
		t.Fatalf("result %+v\n%s", result, output)
	}
	json.Unmarshal([]byte(resticRun("snapshots", "--json", "--tag", "wmi:source:database")), &snapshots)
	if len(snapshots) != 1 {
		t.Fatalf("a failed dump was saved: %+v", snapshots)
	}

	// A failing pre hook stops the backup; post hooks still clean up.
	exitCmd, exitArgs := helper("exit", "4")
	spec.Hooks[0] = agentprotocol.BackupHook{Name: "prepare", Phase: "pre", Command: exitCmd, Args: exitArgs, Timeout: 30, OnFailure: "fail"}
	output, result = run(spec, "run")
	if result.Status != "failed" || result.Error != "The pre hook prepare failed, so nothing was backed up" || len(result.Destinations) != 0 || result.Hooks[0].ExitCode != 4 {
		t.Fatalf("result %+v\n%s", result, output)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "post")); string(b) != "post failed" {
		t.Fatalf("post hook wrote %q", b)
	}

	// Without -backup-commands, hooks and commands are refused, and without
	// -backups nothing runs.
	c.config.BackupCommands = false
	spec.Hooks = nil
	_, result = run(spec, "run")
	if result.Items[1].Protected || !strings.Contains(result.Items[1].Reason, "-backup-commands") {
		t.Fatalf("command allowed: %+v", result.Items)
	}
	c.config.Backups = false
	body, _ := json.Marshal(spec)
	if err := c.backup(ctx, agentprotocol.Task{Kind: "backup", Action: "run", Body: body}, &bytes.Buffer{}, http.Header{}); err == nil || !strings.Contains(err.Error(), "-backups") {
		t.Fatalf("backups not refused: %v", err)
	}
}

// TestBackupRefusesDeletingImmutable checks that the agent never forgets
// or prunes in storage that refuses deletions, whatever Core asks.
func TestBackupRefusesDeletingImmutable(t *testing.T) {
	dir := t.TempDir()
	c, err := New(Config{Core: "https://core.invalid", StateFile: filepath.Join(dir, "state", "identity.json"), Socket: filepath.Join(dir, "d.sock"), Backups: true})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(agentprotocol.Backup{Name: "retention", Destinations: []agentprotocol.BackupDestination{
		{ID: "a", Name: "vault", Repository: "rest:https://vault.example.org/", Immutability: "append-only"}}})
	for _, action := range []string{"forget", "prune"} {
		err := c.backup(context.Background(), agentprotocol.Task{Kind: "backup", Action: action, Body: body}, &bytes.Buffer{}, http.Header{})
		if err == nil || !strings.Contains(err.Error(), "vault is append-only") {
			t.Fatalf("%s: %v", action, err)
		}
	}
}
