package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestBackupSafety covers what must never go wrong with backups, with real
// restic through the agent: data is encrypted at rest, retention of one
// policy never touches another's snapshots in a shared repository,
// tampered data is detected, a cancelled backup releases its repository,
// and only administrators restore, browse, download or reveal keys.
func TestBackupSafety(t *testing.T) {
	f := newBackupFixture(t)
	marker := make([]byte, 12)
	rand.Read(marker)
	secret := "PLAINTEXT-" + hex.EncodeToString(marker)
	src := f.files(map[string]string{"a/secret.txt": strings.Repeat(secret+"\n", 50), "b/data.txt": "policy b\n"})
	repoPath := filepath.Join(f.dir, "shared")
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "shared", "kind": "local", "config": map[string]any{"path": repoPath}, "password": "shared-password"}, 200))
	body := func(name, dir string, retention map[string]any, hooks []map[string]any) map[string]any {
		b := map[string]any{"name": name, "environmentId": f.server, "enabled": true,
			"sources":      []map[string]any{{"name": "files", "kind": "path", "paths": []string{filepath.Join(src, dir)}}},
			"destinations": []map[string]string{{"repositoryId": repo}}}
		if retention != nil {
			b["retention"] = retention
		}
		if hooks != nil {
			b["hooks"] = hooks
			b["env"] = map[string]string{"BACKUP_HELPER": "1", "HELPER_SLEEP": "60s"}
		}
		return b
	}
	policyA := idFrom(f.call("POST", "/api/backup-policies", body("policy-a", "a", map[string]any{"last": 1}, nil), 200))
	policyB := idFrom(f.call("POST", "/api/backup-policies", body("policy-b", "b", nil, nil), 200))
	run := func(policy string) {
		t.Helper()
		if state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202)); state != "succeeded" {
			t.Fatalf("run %s:\n%s", state, output)
		}
	}
	env := []string{"RESTIC_REPOSITORY=" + repoPath, "RESTIC_PASSWORD=shared-password"}
	count := func(policy string) int {
		t.Helper()
		out, err := f.resticCmd(env, "snapshots", "--json", "--no-lock", "--tag", "wmi:policy:"+policy)
		var snaps []any
		if err != nil || json.Unmarshal([]byte(out), &snaps) != nil {
			t.Fatalf("snapshots: %v %s", err, out)
		}
		return len(snaps)
	}

	// 1. Encrypted at rest: no repository file holds the plaintext, and a
	// wrong password opens nothing.
	run(policyB)
	run(policyB)
	run(policyA)
	filepath.Walk(repoPath, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(secret)) {
				t.Fatalf("%s holds the plaintext", p)
			}
		}
		return nil
	})
	if out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + repoPath, "RESTIC_PASSWORD=wrong"}, "snapshots", "--no-lock"); err == nil {
		t.Fatalf("a wrong password opened the repository: %s", out)
	}

	// 2. Retention isolation: policy A keeps its last snapshot; policy B's
	// two in the same repository stay.
	run(policyA)
	if a, b := count(policyA), count(policyB); a != 1 || b != 2 {
		t.Fatalf("after policy A's retention: A %d, B %d", a, b)
	}

	// 3. Cancelling a running backup stops it and releases the repository.
	slow := idFrom(f.call("POST", "/api/backup-policies", body("slow", "b", nil, []map[string]any{{"name": "wait", "phase": "pre", "command": os.Args[0],
		"args": []string{"-test.run=^TestBackupPolicyHelperProcess$"}, "timeout": 120, "onFailure": "fail"}}), 200))
	accepted := f.call("POST", "/api/backup-policies/"+slow+"/run", nil, 202)
	job := idFrom(accepted)
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		var j struct{ Output string }
		json.Unmarshal(f.call("GET", "/api/jobs/"+job, nil, 200), &j)
		if strings.Contains(j.Output, "Running the pre hook wait") {
			break
		}
	}
	f.call("POST", "/api/jobs/"+job+"/cancel", nil, 200)
	if state, output := f.wait(accepted); state != "cancelled" {
		t.Fatalf("cancelled run %s:\n%s", state, output)
	}
	run(policyB)
	if b := count(policyB); b != 3 {
		t.Fatalf("policy B after the cancelled run: %d snapshots", b)
	}

	// 4. Tampered data: a modified pack fails a full integrity check.
	packs, _ := filepath.Glob(filepath.Join(repoPath, "data", "*", "*"))
	if len(packs) == 0 {
		t.Fatal("no packs")
	}
	for _, p := range packs {
		b, _ := os.ReadFile(p)
		os.Chmod(p, 0600)
		b[len(b)/2] ^= 0xff
		os.WriteFile(p, b, 0600)
	}
	if state, output := f.wait(f.call("POST", "/api/backup-repositories/"+repo+"/verify", map[string]any{"environmentId": f.server, "mode": "full"}, 202)); state != "failed" || !strings.Contains(output, "restic repair") {
		t.Fatalf("full check of tampered data %s:\n%s", state, output)
	}
	var repos []struct {
		Name   string
		Verify struct{ Status string }
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].Verify.Status != "damaged" {
		t.Fatalf("repository status %+v", repos)
	}

	// 5. Only administrators restore, browse, download or reveal keys.
	for _, role := range []string{"operator", "viewer"} {
		f.call("POST", "/api/users", map[string]string{"username": "safety-" + role, "password": "safety-long-password", "role": role}, 201)
		jar, _ := cookiejar.New(nil)
		c := &http.Client{Jar: jar, Transport: f.admin.Transport}
		send := func(method, path string, body any) int {
			b, _ := json.Marshal(body)
			req, _ := http.NewRequestWithContext(f.ctx, method, f.srv.URL+path, bytes.NewReader(b))
			req.Header.Set("X-WMI-Request", "1")
			req.Header.Set("Content-Type", "application/json")
			res, err := c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			return res.StatusCode
		}
		if code := send("POST", "/api/auth/login", map[string]string{"username": "safety-" + role, "password": "safety-long-password"}); code != 200 {
			t.Fatalf("%s login %d", role, code)
		}
		for _, r := range []struct{ method, path string }{
			{"POST", "/api/backup-repositories/" + repo + "/restore"},
			{"POST", "/api/backup-restores/plan"},
			{"GET", "/api/backup-snapshots/" + repo + "/browse?path=/"},
			{"POST", "/api/backup-snapshots/" + repo + "/download"},
			{"POST", "/api/backup-repositories/" + repo + "/keys/reveal"},
			{"GET", "/api/backup-repositories/" + repo + "/keys"},
			{"POST", "/api/backup-policies/" + policyA + "/run"},
		} {
			if code := send(r.method, r.path, map[string]any{"environmentId": f.server, "target": "/tmp/x", "reason": "testing access"}); code != 403 {
				t.Fatalf("%s %s %s: %d, want 403", role, r.method, r.path, code)
			}
		}
	}
}
