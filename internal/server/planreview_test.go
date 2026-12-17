package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestRemediationReview covers what happens to a plan before it runs: its
// summary (what it clears and leaves, risk, downtime), a plan for one
// finding, dry runs that pass and that find a moved tag, approval through
// Approvals (administrators only, not the requester, rejection), review
// refused in that mode, automatic plans from a policy rule, a step that
// went stale, and the suggestions and rechecks of findings without a fix.
func TestRemediationReview(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	image := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	vulnerable, patched, newer, proxy := image("a"), image("c"), image("e"), image("b")
	web := &fakeImages{exports: map[string]int{}, tags: map[string]string{},
		names:  map[string]string{vulnerable: "ghcr.io/team/web:1.27.1", proxy: "busybox:1"},
		images: map[string][]string{vulnerable: {"openssl@3.0.9-1", "bash@5.2"}, proxy: {"busybox@1.36.0"}}}
	web.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ghcr.io/team/web:1.27.1", "ImageID": vulnerable, "State": "running", "Health": "healthy"},
		{"Id": strings.Repeat("3", 64), "Names": []string{"/proxy"}, "Image": "busybox:1", "ImageID": proxy, "State": "running",
			"Ports": []map[string]any{{"PublicPort": 8080, "PrivatePort": 80, "Type": "tcp"}}},
	}
	engine := httptest.NewTLSServer(web)
	defer engine.Close()
	type remote struct {
		digest, id string
		packages   []string
	}
	var mu sync.Mutex
	tags := []string{"1.27.1", "1.27.3"}
	registry := map[string]remote{
		"ghcr.io/team/web:1.27.3": {"sha256:" + strings.Repeat("3", 64), patched, []string{"openssl@3.0.11-1~deb12u2", "bash@5.2"}},
		"ghcr.io/team/web:1.27.4": {"sha256:" + strings.Repeat("4", 64), newer, []string{"openssl@3.0.11-1~deb12u2", "bash@5.2"}},
	}
	current := "sha256:" + strings.Repeat("d", 64)

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "planreview_test_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{14}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}},
		"bash":    {{Advisory: "TEMP-0841856-B18BAF", Status: "affected", Severity: "LOW", Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2023-42366", Status: "affected", Severity: "MEDIUM", Ecosystem: "alpine", URL: "https://security.alpinelinux.org/vuln/CVE-2023-42366"}},
	}}
	app.Vulns.Dir = filepath.Join(dir, "work")
	app.Vulns.RemoteDigest = func(_ context.Context, _, ref string) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if r, ok := registry[ref]; ok {
			return r.digest, nil
		}
		return current, nil
	}
	app.Vulns.RemoteTags = func(_ context.Context, _, ref string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(ref, "ghcr.io/team/web") {
			return append([]string{}, tags...), nil
		}
		return []string{"1"}, nil
	}
	app.Vulns.Pull = func(_ context.Context, _, ref string, _ io.Writer) error {
		mu.Lock()
		defer mu.Unlock()
		name, digest, _ := strings.Cut(ref, "@")
		for tag, r := range registry {
			if strings.HasPrefix(tag, name+":") && r.digest == digest {
				web.mu.Lock()
				web.images[r.id], web.tags[ref] = r.packages, r.id
				web.mu.Unlock()
				return nil
			}
		}
		return fmt.Errorf("manifest unknown: %s", ref)
	}
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator := client(), client()
	call := func(c *http.Client, method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, data)
		}
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	wait := func(b []byte) (string, string) {
		t.Helper()
		job := id(b)
		for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "review-admin", "password": "review-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "review-operator", "password": "review-operator-password", "role": "operator"}, 201)
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "review-operator", "password": "review-operator-password"}, 200)
	// The operator is a member of the default workspace, where plans' approvals wait.
	if _, err := db.Exec(ctx, `INSERT INTO workspace_members(workspace_id,user_id,role,added_by) SELECT '00000000-0000-4000-8000-000000000001',id,'admin','test' FROM users WHERE username='review-operator'`); err != nil {
		t.Fatal(err)
	}
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	shop := id(call(admin, "POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))

	if state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	check := func() {
		t.Helper()
		if state, output := wait(call(operator, "POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": shop}, 202)); state != "succeeded" {
			t.Fatal(output)
		}
	}
	check()
	type finding struct{ ID, Advisory string }
	find := func(advisory string) finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/findings?state=all", nil, 200), &page)
		for _, f := range page.Items {
			if f.Advisory == advisory {
				return f
			}
		}
		t.Fatalf("%s not found", advisory)
		return finding{}
	}
	openssl, busybox := find("CVE-2023-5363"), find("CVE-2023-42366")

	// Without a fix: what limits the risk, and when it is checked again.
	var fix struct {
		State       string
		Suggestions []struct{ Kind, Detail string }
	}
	json.Unmarshal(call(operator, "GET", "/api/vulnerabilities/findings/"+busybox.ID+"/fixes", nil, 200), &fix)
	kinds := []string{}
	for _, s := range fix.Suggestions {
		kinds = append(kinds, s.Kind)
	}
	if fix.State != "no-fix" || strings.Join(kinds, ",") != "ports,advisory,accept" || !strings.Contains(fix.Suggestions[0].Detail, "proxy publishes 8080->80/tcp") || !strings.Contains(fix.Suggestions[2].Detail, "looks for a fix again on") {
		t.Fatalf("suggestions %+v", fix)
	}
	var due []finding
	json.Unmarshal(call(operator, "GET", "/api/vulnerabilities/rechecks", nil, 200), &due)
	if len(due) != 0 {
		t.Fatalf("due before their date %+v", due)
	}
	if _, err := db.Exec(ctx, `UPDATE vuln_findings SET recheck_at=now()-interval '1 day' WHERE id::text=$1`, busybox.ID); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(call(operator, "GET", "/api/vulnerabilities/rechecks", nil, 200), &due)
	if len(due) != 1 || due[0].ID != busybox.ID {
		t.Fatalf("rechecks %+v", due)
	}

	type plan struct {
		ID, Status, ReviewedBy, ApprovalID, Auto string
		Summary                                  struct {
			Clears, Likely, Remains []struct{ ID, Advisory, Reason string }
			Risk                    string
			Steps                   int
			Downtime                struct{ Seconds, Longest int }
		}
		DryRun *struct {
			OK    bool
			Steps []struct {
				Action string
				OK     bool
				Checks []struct {
					Name, Detail string
					OK           bool
				}
				Changes []string
			}
		}
		Items []struct{ Action string }
	}
	generate := func(c *http.Client, name string, filter map[string]any) plan {
		t.Helper()
		var p plan
		json.Unmarshal(call(c, "POST", "/api/vulnerabilities/plans", map[string]any{"name": name, "filter": filter}, 200), &p)
		return p
	}
	read := func(p plan) plan {
		var out plan
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/plans/"+p.ID, nil, 200), &out)
		return out
	}
	// A plan for one finding, and one for the server with what remains.
	one := generate(operator, "Fix openssl", map[string]any{"findings": []string{openssl.ID}})
	if len(one.Items) != 1 || one.Items[0].Action != "update-image" || len(one.Summary.Clears) != 1 || len(one.Summary.Remains) != 0 || one.Summary.Risk != "low" || one.Summary.Downtime.Seconds != 30 {
		t.Fatalf("one finding %+v", one)
	}
	all := generate(operator, "Fix shop", map[string]any{"environment": shop})
	reasons := []string{}
	for _, r := range all.Summary.Remains {
		reasons = append(reasons, r.Advisory+": "+r.Reason)
	}
	if all.Summary.Steps != 1 || len(all.Summary.Clears) != 1 || strings.Join(reasons, "; ") != "CVE-2023-42366: No fixed version exists; TEMP-0841856-B18BAF: No fixed version exists" {
		t.Fatalf("summary %+v", all.Summary)
	}

	// Dry runs: the registry still serves the checked image; then the tag
	// moves.
	dry := func(p plan) plan {
		t.Helper()
		if state, output := wait(call(operator, "POST", "/api/vulnerabilities/plans/"+p.ID+"/dry-run", nil, 202)); state != "succeeded" {
			t.Fatal(output)
		}
		return read(p)
	}
	d := dry(one)
	if d.DryRun == nil || !d.DryRun.OK || len(d.DryRun.Steps) != 1 || !strings.Contains(fmt.Sprint(d.DryRun.Steps[0].Checks), "is still the checked image") || d.DryRun.Steps[0].Changes[0] != "Recreate web with ghcr.io/team/web:1.27.3" {
		t.Fatalf("dry run %+v", d.DryRun)
	}
	mu.Lock()
	moved := registry["ghcr.io/team/web:1.27.3"]
	moved.digest = "sha256:" + strings.Repeat("9", 64)
	registry["ghcr.io/team/web:1.27.3"] = moved
	mu.Unlock()
	if d = dry(one); d.DryRun.OK || !strings.Contains(fmt.Sprint(d.DryRun.Steps[0].Checks), "The tag moved since it was checked") {
		t.Fatalf("moved tag %+v", d.DryRun)
	}
	mu.Lock()
	moved.digest = "sha256:" + strings.Repeat("3", 64)
	registry["ghcr.io/team/web:1.27.3"] = moved
	mu.Unlock()

	// Approvals: requested by the operator, answered by an administrator.
	var policy map[string]any
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/policy", nil, 200), &policy)
	call(operator, "POST", "/api/vulnerabilities/plans/"+one.ID+"/approval", nil, 409)
	policy["patching"] = map[string]any{"approval": map[string]any{"mode": "approvals", "noSelfApproval": true, "expiresHours": 24}}
	json.Unmarshal(call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200), &policy)
	call(admin, "PUT", "/api/vulnerabilities/plans/"+one.ID+"/review", map[string]any{}, 409)
	var approval struct {
		ID, Kind, Description string
		Roles                 []string
	}
	json.Unmarshal(call(operator, "POST", "/api/vulnerabilities/plans/"+one.ID+"/approval", nil, 200), &approval)
	if approval.Kind != "remediation" || !strings.Contains(approval.Description, "Clears 1 findings") || len(approval.Roles) != 1 {
		t.Fatalf("approval %+v", approval)
	}
	call(operator, "POST", "/api/vulnerabilities/plans/"+one.ID+"/approval", nil, 409)
	if p := read(one); p.Status != "pending" || p.ApprovalID != approval.ID {
		t.Fatalf("pending %+v", p)
	}
	var waiting []struct {
		ID         string
		CanRespond bool
		Why        string
	}
	json.Unmarshal(call(operator, "GET", "/api/approvals", nil, 200), &waiting)
	if len(waiting) != 1 || waiting[0].CanRespond || !strings.Contains(waiting[0].Why, "admin") {
		t.Fatalf("the operator could answer: %+v", waiting)
	}
	call(operator, "POST", "/api/approvals/"+approval.ID+"/approve", map[string]any{}, 403)
	call(admin, "POST", "/api/approvals/"+approval.ID+"/approve", map[string]any{}, 200)
	if p := read(one); p.Status != "reviewed" || p.ReviewedBy != "review-admin" {
		t.Fatalf("approved %+v", p)
	}
	// Rejected, and an administrator's own request needs someone else.
	json.Unmarshal(call(operator, "POST", "/api/vulnerabilities/plans/"+all.ID+"/approval", nil, 200), &approval)
	call(admin, "POST", "/api/approvals/"+approval.ID+"/reject", map[string]any{"message": "not this week"}, 200)
	if p := read(all); p.Status != "rejected" {
		t.Fatalf("rejected %+v", p)
	}
	own := generate(admin, "Mine", map[string]any{"findings": []string{openssl.ID}})
	json.Unmarshal(call(admin, "POST", "/api/vulnerabilities/plans/"+own.ID+"/approval", nil, 200), &approval)
	call(admin, "POST", "/api/approvals/"+approval.ID+"/approve", map[string]any{}, 403)

	// An automatic rule plans and schedules patch tags in the next window.
	tomorrow := int(time.Now().UTC().Add(24 * time.Hour).Weekday())
	policy["windows"] = []map[string]any{{"name": "Nightly", "days": []int{tomorrow}, "start": "02:00", "end": "04:00", "timezone": "UTC"}}
	policy["patching"] = map[string]any{"approval": map[string]any{"mode": "review"}, "auto": []map[string]any{{"name": "Patch tags", "sources": []string{"image-tag"}, "maxRisk": "low"}}}
	json.Unmarshal(call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200), &policy)
	check()
	var plans []plan
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/plans", nil, 200), &plans)
	var auto *plan
	for i := range plans {
		if plans[i].Auto == "Patch tags" {
			auto = &plans[i]
		}
	}
	if auto == nil || auto.Status != "reviewed" || auto.ReviewedBy != "policy: Patch tags" || len(auto.Items) != 1 {
		t.Fatalf("automatic plan %+v", plans)
	}
	var runs []struct{ Status string }
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+auto.ID, nil, 200), &runs)
	if len(runs) != 1 || runs[0].Status != "scheduled" {
		t.Fatalf("automatic run %+v", runs)
	}

	// The approved plan goes stale when its update is no longer offered.
	mu.Lock()
	tags = []string{"1.27.1", "1.27.4"}
	mu.Unlock()
	check()
	state, output := wait(call(admin, "POST", "/api/vulnerabilities/plans/"+one.ID+"/runs", map[string]any{"when": "now"}, 202))
	var ran []struct {
		Status string
		Steps  []struct{ Status, Detail string }
	}
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+one.ID, nil, 200), &ran)
	if state != "failed" || ran[0].Steps[0].Status != "stale" || !strings.Contains(ran[0].Steps[0].Detail, "no longer offered") {
		t.Fatalf("%s %+v\n%s", state, ran, output)
	}
}
