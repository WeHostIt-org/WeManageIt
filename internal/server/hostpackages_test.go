package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/agent"
	"wemanageit/internal/modules/jobs"
)

// TestPackageManagerHelperProcess plays apt and systemctl for
// TestHostPackageUpdates, in the fake host root WMI_PACKAGE_ROOT names.
func TestPackageManagerHelperProcess(t *testing.T) {
	root := os.Getenv("WMI_PACKAGE_ROOT")
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if root == "" || len(args) < 3 || args[0] != "chroot" {
		return
	}
	upgraded, _ := os.ReadFile(filepath.Join(root, "upgraded"))
	command := strings.Join(args[2:], " ")
	switch {
	case command == "apt list --upgradable":
		fmt.Println("Listing... Done")
		if !strings.Contains(string(upgraded), "openssl") {
			fmt.Println("openssl/noble-updates,noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]")
		}
		if !strings.Contains(string(upgraded), "curl") {
			fmt.Println("curl/noble-updates 8.5.0-2ubuntu10.5 amd64 [upgradable from: 8.5.0-2ubuntu10.4]")
		}
	case command == "apt-get update":
		fmt.Println("Reading package lists... Done")
	case strings.HasPrefix(command, "apt-get install -y --only-upgrade "):
		packages := args[6:]
		fmt.Printf("Setting up %s ...\n", strings.Join(packages, " "))
		os.WriteFile(filepath.Join(root, "upgraded"), []byte(string(upgraded)+strings.Join(packages, " ")+"\n"), 0644)
		if strings.Contains(command, "openssl") {
			os.WriteFile(filepath.Join(root, "run", "reboot-required"), []byte("*** System restart required ***\n"), 0644)
		}
	case command == "systemctl --no-block reboot" && os.Getenv("SYSTEMD_IGNORE_CHROOT") == "1":
		os.WriteFile(filepath.Join(root, "rebooting"), nil, 0644)
	default:
		fmt.Fprintln(os.Stderr, "unexpected", command)
		os.Exit(2)
	}
	os.Exit(0)
}

// TestHostPackageUpdates reviews a plan from a server's latest check and
// runs it through the real agent: maintenance windows, the upgrade, a
// restart verified by the new boot time, a new check, the verifying
// Procedure and the recorded evidence.
func TestHostPackageUpdates(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	write("etc/os-release", "ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n")
	write("var/lib/apt/lists/archive_Packages", "metadata")
	write("proc/uptime", "100000.00 1.00\n")
	os.MkdirAll(filepath.Join(root, "run"), 0755)
	t.Setenv("WMI_PACKAGE_ROOT", root)
	helper := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestPackageManagerHelperProcess$", "--", name}, args...)...)
	}
	f := newBackupFixture(t, func(c *agent.Config) { c.HostRoot, c.OSUpdates, c.OSCommand = root, true, helper })
	f.app.Hosts.RebootPoll = 200 * time.Millisecond

	// A restart restarts the agent, with the host's new boot time.
	rebooted := make(chan struct{})
	go func() {
		defer close(rebooted)
		for f.ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(root, "rebooting")); err == nil {
				time.Sleep(500 * time.Millisecond)
				f.stopAgent()
				write("proc/uptime", "5.00 1.00\n")
				os.Remove(filepath.Join(root, "run", "reboot-required"))
				os.Remove(filepath.Join(root, "rebooting"))
				time.Sleep(time.Second)
				f.startAgent()
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	// The verifying Procedure is replaced by an execution that succeeds or
	// fails on request.
	verify := "succeed"
	f.app.Jobs.Handle("test.verify", func(ctx context.Context, raw json.RawMessage, out io.Writer) error {
		fmt.Fprintln(out, "verifying")
		if verify != "succeed" {
			return errors.New("the service did not answer")
		}
		return nil
	})
	f.app.Hosts.Procedure = func(ctx context.Context, id string) (jobs.Prepared, error) {
		return jobs.Prepare("test.verify", "verify", "Verify web", map[string]string{"id": id})
	}

	base := "/api/environments/" + f.server + "/host/"
	f.call("PUT", base+"settings", map[string]any{"enabled": true}, 200)
	f.call("POST", base+"update-plans", map[string]any{}, 409)
	f.call("POST", base+"updates/check", nil, 200)
	var procedure struct{ ID string }
	json.Unmarshal(f.call("POST", "/api/procedures", map[string]any{"name": "Verify web", "description": "", "stages": []map[string]any{{"name": "Check", "steps": []map[string]any{{"action": "image.updates", "targets": []string{f.server}, "tags": []string{}}}}}}, 200), &procedure)

	type plan struct {
		ID, Reboot, Digest string
		Packages           []struct{ Name, Available string }
		Commands           []string
		Stale              bool
		Runs               []struct {
			Status, Override, Message string
			ScheduledFor              *time.Time
			Evidence                  struct {
				Gate                               string
				Upgraded, Remaining                []string
				RebootRequired, Rebooted, Verified bool
				RebootRequiredAfter                bool
				BootBefore, BootAfter              *time.Time
				ProcedureJob, ProcedureState       string
			}
		}
	}
	f.call("POST", base+"update-plans", map[string]any{"packages": []string{"nope"}}, 400)
	f.call("POST", base+"update-plans", map[string]any{"reboot": "sometimes"}, 400)
	f.call("POST", base+"update-plans", map[string]any{"procedureId": "00000000-0000-4000-8000-000000000000"}, 400)
	var p plan
	json.Unmarshal(f.call("POST", base+"update-plans", map[string]any{"packages": []string{"openssl"}, "reboot": "if-required", "procedureId": procedure.ID}, 200), &p)
	if len(p.Packages) != 1 || p.Packages[0].Name != "openssl" || p.Packages[0].Available != "3.0.13-0ubuntu3.4" ||
		strings.Join(p.Commands, "; ") != "apt-get update; apt-get install -y --only-upgrade openssl; systemctl --no-block reboot (when the server asks for a restart)" {
		t.Fatalf("plan %+v", p)
	}

	// Required windows: outside one, a run waits for it unless a reason is given.
	var settings struct{ Version int }
	json.Unmarshal(f.call("GET", "/api/host-updates/settings", nil, 200), &settings)
	start := time.Now().UTC().Add(2 * time.Hour)
	window := map[string]any{"name": "Nightly", "days": []int{0, 1, 2, 3, 4, 5, 6}, "start": start.Format("15:04"), "end": start.Add(time.Hour).Format("15:04"), "timezone": "UTC"}
	f.call("PUT", "/api/host-updates/settings", map[string]any{"windows": []any{}, "requireWindow": true, "rebootMinutes": 5, "version": settings.Version}, 400)
	f.call("PUT", "/api/host-updates/settings", map[string]any{"windows": []any{window}, "requireWindow": true, "rebootMinutes": 1, "version": settings.Version}, 400)
	f.call("PUT", "/api/host-updates/settings", map[string]any{"windows": []any{window}, "requireWindow": true, "rebootMinutes": 5, "version": settings.Version}, 200)
	f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": "other", "when": "now"}, 409)
	if msg := string(f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "now"}, 409)); !strings.Contains(msg, "maintenance windows") {
		t.Fatal(msg)
	}
	var scheduled struct {
		ID           string
		ScheduledFor time.Time
	}
	json.Unmarshal(f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "window"}, 200), &scheduled)
	if scheduled.ScheduledFor.Sub(start) > time.Minute || start.Sub(scheduled.ScheduledFor) > time.Minute {
		t.Fatalf("scheduled for %v, window at %v", scheduled.ScheduledFor, start)
	}
	f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "now", "override": "urgent"}, 409)
	f.call("POST", "/api/host-update-runs/"+scheduled.ID+"/cancel", nil, 200)
	f.call("POST", "/api/host-update-runs/"+scheduled.ID+"/cancel", nil, 409)

	// With a reason it runs now: upgrade, restart, check and Procedure.
	state, output := f.wait(f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "now", "override": "urgent OpenSSL fix"}, 202))
	for _, want := range []string{"Upgrading 1 package(s): openssl.", "apt-get install -y --only-upgrade openssl", "Restarting the server.", "Back: running since", "Verifying with Verify web", "Verified: the packages are upgraded, the server restarted and the Procedure succeeded."} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("run %s lacks %q:\n%s", state, want, output)
		}
	}
	// The agent stops soon after the restart command, as a server going
	// down does; on a slow run its answer is lost and the new boot time
	// decides instead. Both are correct.
	if !strings.Contains(output, "The restart is queued.") && !strings.Contains(output, "The agent did not confirm the restart; checking whether the server restarted.") {
		t.Fatalf("restart neither confirmed nor checked:\n%s", output)
	}
	<-rebooted
	var plans []plan
	json.Unmarshal(f.call("GET", base+"update-plans", nil, 200), &plans)
	run := plans[0].Runs[0]
	ev := run.Evidence
	if run.Status != "succeeded" || run.Override != "urgent OpenSSL fix" || ev.Gate != "passed" || strings.Join(ev.Upgraded, ",") != "openssl" || len(ev.Remaining) != 0 ||
		!ev.RebootRequired || !ev.Rebooted || ev.RebootRequiredAfter || !ev.Verified || ev.ProcedureState != "succeeded" || ev.ProcedureJob == "" ||
		ev.BootBefore == nil || ev.BootAfter == nil || ev.BootAfter.Sub(*ev.BootBefore) < 24*time.Hour || plans[0].Runs[1].Status != "cancelled" {
		t.Fatalf("run %+v", plans[0].Runs)
	}
	// The run's checks replaced the reviewed one: the plan is stale and
	// the latest check lists only curl.
	if !plans[0].Stale {
		t.Fatal("plan not stale")
	}
	f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "now", "override": "again"}, 409)

	// Scheduled for the window, it starts when the window opens, as the
	// administrator who scheduled it; a Procedure that fails fails the run,
	// without a restart.
	verify = "fail"
	json.Unmarshal(f.call("POST", base+"update-plans", map[string]any{"reboot": "never", "procedureId": procedure.ID}, 200), &p)
	if len(p.Packages) != 1 || p.Packages[0].Name != "curl" || len(p.Commands) != 2 {
		t.Fatalf("second plan %+v", p)
	}
	json.Unmarshal(f.call("POST", "/api/host-update-plans/"+p.ID+"/run", map[string]any{"digest": p.Digest, "when": "window"}, 200), &scheduled)
	if _, err := f.db.Exec(f.ctx, `UPDATE host_package_runs SET scheduled_for=now()-interval '1 minute' WHERE id::text=$1`, scheduled.ID); err != nil {
		t.Fatal(err)
	}
	// The scheduler's first pass starts the due run; it is stopped once the
	// run has its job, not after a fixed time, so a slow machine still
	// gets through the pass.
	runCtx, stopRun := context.WithCancel(f.ctx)
	runDone := make(chan struct{})
	go func() { defer close(runDone); f.app.Hosts.Run(runCtx, time.Hour) }()
	var job string
	var startErr error
	for deadline := time.Now().Add(2 * time.Minute); ; {
		startErr = f.db.QueryRow(f.ctx, `SELECT r.job_id::text FROM host_package_runs r JOIN jobs j ON j.id=r.job_id WHERE r.id::text=$1 AND j.actor='backup-admin'`, scheduled.ID).Scan(&job)
		if startErr == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stopRun()
	<-runDone
	if startErr != nil {
		t.Fatalf("scheduled run not started: %v", startErr)
	}
	state, output = f.wait([]byte(`{"id":"` + job + `"}`))
	if state != "failed" || !strings.Contains(output, "The verifying Procedure failed") || strings.Contains(output, "Restarting") {
		t.Fatalf("failing verification %s:\n%s", state, output)
	}
	json.Unmarshal(f.call("GET", base+"update-plans", nil, 200), &plans)
	if r := plans[0].Runs[0]; r.Status != "failed" || r.Evidence.Verified || r.Evidence.Rebooted || r.Evidence.ProcedureState != "failed" || strings.Join(r.Evidence.Upgraded, ",") != "curl" {
		t.Fatalf("failed run %+v", r)
	}
}
