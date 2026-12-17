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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// TestVulnerabilityCandidates finds and checks updates that would fix
// findings, against a fake engine and registry: a newer patch tag that
// clears a finding, a minor tag that clears it but adds a critical one, a
// rebuilt floating tag (new digest), clean-up of what the check pulled,
// fix states with recheck dates, findings counts unchanged by candidates,
// a plan that updates the containers, a rollback when the update is
// unhealthy, and verification by rescan.
func TestVulnerabilityCandidates(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	image := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	vulnerable, patched, minor, proxy, rebuilt := image("a"), image("c"), image("e"), image("b"), image("f")
	web := &fakeImages{exports: map[string]int{}, tags: map[string]string{},
		names: map[string]string{vulnerable: "ghcr.io/team/web:1.27.1", proxy: "busybox:1"},
		images: map[string][]string{
			vulnerable: {"openssl@3.0.9-1", "bash@5.2"},
			proxy:      {"busybox@1.36.0"},
		}}
	web.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/web"}, "Image": "ghcr.io/team/web:1.27.1", "ImageID": vulnerable, "State": "running", "Health": "healthy"},
		{"Id": strings.Repeat("3", 64), "Names": []string{"/proxy"}, "Image": "busybox:1", "ImageID": proxy, "State": "running"},
	}
	container := func(name string) map[string]any {
		for _, c := range web.containers {
			if c["Names"].([]string)[0] == "/"+name {
				return c
			}
		}
		return nil
	}
	engine := httptest.NewTLSServer(web)
	defer engine.Close()
	// The registry: what each tag is now, and the image a pull brings.
	type remote struct {
		digest, id string
		packages   []string
	}
	registry := map[string]remote{
		"ghcr.io/team/web:1.27.1": {"sha256:" + strings.Repeat("d", 64), vulnerable, nil},
		"ghcr.io/team/web:1.27.3": {"sha256:" + strings.Repeat("3", 64), patched, []string{"openssl@3.0.11-1~deb12u2", "bash@5.2"}},
		"ghcr.io/team/web:1.28.0": {"sha256:" + strings.Repeat("8", 64), minor, []string{"openssl@3.0.11-1~deb12u2", "bash@5.2", "curl@7.88.1"}},
		"busybox:1":               {"sha256:" + strings.Repeat("9", 64), rebuilt, []string{"busybox@1.36.1-r1"}},
	}
	byDigest := func(ref string) (string, remote, bool) {
		name, digest, _ := strings.Cut(ref, "@")
		for tag, r := range registry {
			if strings.HasPrefix(tag, name+":") && r.digest == digest {
				return tag, r, true
			}
		}
		return "", remote{}, false
	}

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "candidates_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{11}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"bash":    {{Advisory: "TEMP-0841856-B18BAF", Status: "affected", Severity: "LOW", Source: "Debian Security Tracker", Ecosystem: "debian"}},
		"curl":    {{Advisory: "CVE-2023-38545", Fixed: "7.88.1-10+deb12u4", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2022-48174", Fixed: "1.36.1-r1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "alpine"}},
	}}
	app.Vulns.Dir = filepath.Join(dir, "work")
	var mu sync.Mutex
	pulls, removedBackups := []string{}, []string{}
	unhealthy := false
	app.Vulns.RemoteDigest = func(_ context.Context, _, ref string) (string, error) {
		if r, ok := registry[ref]; ok {
			return r.digest, nil
		}
		return "", fmt.Errorf("no such tag %s", ref)
	}
	app.Vulns.RemoteTags = func(_ context.Context, _, ref string) ([]string, error) {
		if strings.HasPrefix(ref, "ghcr.io/team/web:") {
			return []string{"1.27.0", "1.27.1", "1.27.2", "1.27.3", "1.28.0", "1.28.0-rc1", "latest"}, nil
		}
		return []string{"1", "1.36", "latest"}, nil
	}
	app.Vulns.Pull = func(_ context.Context, _, ref string, _ io.Writer) error {
		_, r, ok := byDigest(ref)
		if !ok {
			return fmt.Errorf("manifest unknown: %s", ref)
		}
		mu.Lock()
		pulls = append(pulls, ref)
		mu.Unlock()
		web.mu.Lock()
		defer web.mu.Unlock()
		web.images[r.id] = r.packages
		web.tags[ref] = r.id
		return nil
	}
	// Replacing a container: a pull brings what the registry serves for the
	// reference; without pulling, what the reference is tagged as.
	app.Vulns.ReplaceImage = func(_ context.Context, _, name, ref string, pull bool, _ io.Writer) (string, string, error) {
		web.mu.Lock()
		defer web.mu.Unlock()
		c := container(name)
		previous := c["Image"].(string)
		id := web.tags[ref]
		if pull {
			r, ok := registry[ref]
			if !ok {
				return "", "", fmt.Errorf("no such image %s", ref)
			}
			id = r.id
			web.images[id] = r.packages
			if unhealthy {
				c["Health"] = "unhealthy"
			}
		} else {
			c["Health"] = "healthy"
		}
		if id == "" {
			return "", "", fmt.Errorf("%s is not on the server", ref)
		}
		c["Image"], c["ImageID"] = ref, id
		return "wmi-backup-" + name + fmt.Sprint(len(pulls)), previous, nil
	}
	app.Vulns.RemoveContainer = func(_ context.Context, _, name string) error {
		mu.Lock()
		defer mu.Unlock()
		removedBackups = append(removedBackups, name)
		return nil
	}
	app.Vulns.Redeploy = func(context.Context, environments.Environment, vulnerabilities.Target, bool, io.Writer) error {
		t.Fatal("containers are replaced with their new image, not redeployed")
		return nil
	}
	startLeader(t, app)
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin, operator, viewer := client(), client(), client()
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
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "cand-admin", "password": "cand-long-password", "setupToken": "setup"}, 200)
	for name, role := range map[string]string{"cand-operator": "operator", "cand-viewer": "viewer"} {
		call(admin, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": role}, 201)
	}
	call(operator, "POST", "/api/auth/login", map[string]string{"username": "cand-operator", "password": "cand-operator-password"}, 200)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "cand-viewer", "password": "cand-viewer-password"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	shop := id(call(admin, "POST", "/api/environments", map[string]any{"name": "shop", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))

	// The policy: patch and minor tags, two per image; checks on request.
	var policy map[string]any
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/policy", nil, 200), &policy)
	if p := policy["patching"].(map[string]any); p["autoCheck"] != false || p["tags"] != "minor" || p["maxPerImage"] != float64(3) || p["recheckDays"] != float64(7) {
		t.Fatalf("patching defaults %v", p)
	}
	policy["patching"] = map[string]any{"tags": "huge"}
	call(admin, "PUT", "/api/vulnerabilities/policy", policy, 400)
	policy["patching"] = map[string]any{"tags": "minor", "maxPerImage": 2, "recheckDays": 10}
	policy["remediation"] = map[string]any{"batchSize": 1, "failureLimit": 2, "healthSeconds": 5}
	call(admin, "PUT", "/api/vulnerabilities/policy", policy, 200)

	if state, output := wait(call(admin, "POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": shop}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	type finding struct {
		ID, Advisory, FixState, Workflow string
		RecheckAt                        *time.Time
	}
	list := func(query string) []finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/findings"+query, nil, 200), &page)
		return page.Items
	}
	find := func(advisory string) finding {
		t.Helper()
		for _, f := range list("?state=all") {
			if f.Advisory == advisory {
				return f
			}
		}
		t.Fatalf("%s not found", advisory)
		return finding{}
	}
	overview := func() map[string]int {
		var o struct{ Open map[string]int }
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities", nil, 200), &o)
		return o.Open
	}
	before := overview()
	if f := find("CVE-2023-5363"); f.FixState != "unchecked" {
		t.Fatalf("before checking: %+v", f)
	}

	// Checking for fixes: operators may, viewers may not.
	call(viewer, "POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": shop}, 403)
	call(operator, "POST", "/api/vulnerabilities/candidates/check", map[string]any{}, 400)
	state, output := wait(call(operator, "POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": shop}, 202))
	if state != "succeeded" {
		t.Fatal(output)
	}
	// Pulled by digest, so the tag the server runs did not move; the
	// patch and minor tags, and the rebuilt busybox:1, but not 1.27.2 or
	// the release candidate.
	slices.Sort(pulls)
	if want := []string{"busybox@" + registry["busybox:1"].digest, "ghcr.io/team/web@" + registry["ghcr.io/team/web:1.27.3"].digest, "ghcr.io/team/web@" + registry["ghcr.io/team/web:1.28.0"].digest}; !slices.Equal(pulls, want) {
		t.Fatalf("pulls %v\n%s", pulls, output)
	}
	// Nothing runs the checked images, so they were removed again.
	slices.Sort(web.removed)
	if !slices.Equal(web.removed, []string{patched, minor, rebuilt}) {
		t.Fatalf("removed %v", web.removed)
	}
	// Candidates leave the counts alone: the minor tag's curl finding is
	// not open anywhere.
	if after := overview(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("counts changed by checking: %v → %v", before, after)
	}
	type fixInfo struct {
		State      string
		RecheckAt  *time.Time
		Candidates []struct {
			Source, Candidate, Risk, State string
			Detail                         struct {
				Change     string
				Removed    bool
				Introduces []struct{ Advisory, Severity string }
			}
			Verdicts []struct{ FindingID, Verdict, Evidence string }
		}
	}
	fixes := func(c *http.Client, f finding) fixInfo {
		var info fixInfo
		json.Unmarshal(call(c, "GET", "/api/vulnerabilities/findings/"+f.ID+"/fixes", nil, 200), &info)
		return info
	}
	openssl := find("CVE-2023-5363")
	info := fixes(viewer, openssl)
	if openssl.FixState != "available" || info.State != "available" || len(info.Candidates) != 2 {
		t.Fatalf("openssl fixes %+v %+v", openssl, info)
	}
	for _, c := range info.Candidates {
		switch c.Candidate {
		case "ghcr.io/team/web:1.27.3":
			if c.Source != "image-tag" || c.Detail.Change != "patch" || c.Risk != "low" || !c.Detail.Removed || len(c.Detail.Introduces) != 0 {
				t.Fatalf("patch candidate %+v", c)
			}
		case "ghcr.io/team/web:1.28.0":
			if c.Detail.Change != "minor" || c.Risk != "high" || len(c.Detail.Introduces) != 1 || c.Detail.Introduces[0].Advisory != "CVE-2023-38545" {
				t.Fatalf("minor candidate %+v", c)
			}
		default:
			t.Fatalf("unexpected candidate %+v", c)
		}
		for _, v := range c.Verdicts {
			if v.FindingID == openssl.ID && (v.Verdict != "clears" || !strings.Contains(v.Evidence, "Not reported in "+c.Candidate)) {
				t.Fatalf("verdict %+v", v)
			}
		}
	}
	// No fix exists for the provisional bash advisory; the updates still
	// have it, and it is looked at again after the policy's days.
	temp := find("TEMP-0841856-B18BAF")
	if info := fixes(admin, temp); temp.FixState != "no-fix" || temp.RecheckAt == nil || temp.RecheckAt.Before(time.Now().Add(9*24*time.Hour)) || len(info.Candidates) != 2 || info.Candidates[0].Verdicts[1].Verdict != "still-affected" {
		t.Fatalf("no-fix %+v %+v", temp, info)
	}
	if busybox := find("CVE-2022-48174"); busybox.FixState != "available" || fixes(admin, busybox).Candidates[0].Source != "image-digest" {
		t.Fatalf("rebuilt tag %+v", busybox)
	}
	if got := list("?fix=available"); len(got) != 2 {
		t.Fatalf("fix=available %+v", got)
	}
	call(admin, "GET", "/api/vulnerabilities/findings?fix=soon", nil, 400)
	var all []struct{ Candidate string }
	json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/candidates?environment="+shop, nil, 200), &all)
	if len(all) != 3 {
		t.Fatalf("candidates %+v", all)
	}

	// A plan updates both containers: web to the low-risk patch tag, and
	// busybox to its rebuilt image; the bash finding has no fix.
	var plan struct {
		ID    string
		Items []struct{ Action, Target, FixedImage, Risk, Detail string }
	}
	json.Unmarshal(call(operator, "POST", "/api/vulnerabilities/plans", map[string]any{"name": "Update shop", "filter": map[string]any{"environment": shop}}, 200), &plan)
	actions := []string{}
	for _, item := range plan.Items {
		actions = append(actions, item.Action+" "+item.Target+" "+item.FixedImage)
	}
	slices.Sort(actions)
	if !slices.Equal(actions, []string{"no-fix ghcr.io/team/web:1.27.1 ", "update-image busybox:1 busybox:1", "update-image ghcr.io/team/web:1.27.1 ghcr.io/team/web:1.27.3"}) {
		t.Fatalf("plan %q", actions)
	}
	call(admin, "PUT", "/api/vulnerabilities/plans/"+plan.ID+"/review", map[string]any{"note": "ok"}, 200)
	type run struct {
		Status string
		Steps  []struct {
			Action, Target, Status, Detail string
			Resolved                       []string
			Rollback                       struct {
				Attempted bool
				Result    string
			}
		}
	}
	lastRun := func() run {
		var runs []run
		json.Unmarshal(call(admin, "GET", "/api/vulnerabilities/runs?plan="+plan.ID, nil, 200), &runs)
		return runs[0]
	}
	// Unhealthy after the update: back to the image that ran before,
	// without pulling, and both stopped originals are removed.
	unhealthy = true
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	r := lastRun()
	if state != "failed" || r.Status != "failed" {
		t.Fatalf("%s %+v\n%s", state, r, output)
	}
	for _, s := range r.Steps {
		if s.Action == "update-image" && (s.Status != "rolled-back" || !s.Rollback.Attempted || s.Rollback.Result != "Restored the previous images") {
			t.Fatalf("%+v\n%s", s, output)
		}
	}
	web.mu.Lock()
	restored := container("proxy")["ImageID"] == proxy && container("web")["ImageID"] == vulnerable && container("web")["Image"] == "ghcr.io/team/web:1.27.1" && container("web")["Health"] == "healthy"
	web.mu.Unlock()
	// Each container's original from the update and from the rollback.
	if !restored || len(removedBackups) != 4 {
		t.Fatalf("rollback %v %v\n%s", restored, removedBackups, output)
	}
	if f := find("CVE-2023-5363"); f.Workflow == "verified" {
		t.Fatal("verified after a rollback")
	}
	// Healthy: updated, rescanned and verified, with the backups removed.
	unhealthy = false
	removedBackups = nil
	state, output = wait(call(admin, "POST", "/api/vulnerabilities/plans/"+plan.ID+"/runs", map[string]any{"when": "now"}, 202))
	if r = lastRun(); state != "succeeded" || r.Status != "succeeded" {
		t.Fatalf("%s %+v\n%s", state, r, output)
	}
	web.mu.Lock()
	if container("web")["Image"] != "ghcr.io/team/web:1.27.3" || container("web")["ImageID"] != patched || container("proxy")["ImageID"] != rebuilt {
		t.Fatalf("containers %v", web.containers)
	}
	web.mu.Unlock()
	if len(removedBackups) != 2 {
		t.Fatalf("backups %v", removedBackups)
	}
	for _, advisory := range []string{"CVE-2023-5363", "CVE-2022-48174"} {
		if f := find(advisory); f.Workflow != "verified" {
			t.Fatalf("%s %+v", advisory, f)
		}
	}
	// The image it runs now came from a check; it counts once it is in use.
	if after := overview(); after["HIGH"] != 0 || after["CRITICAL"] != 0 {
		t.Fatalf("after updating %v", after)
	}
}
