package server

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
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

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// fakeApps is a plugin that manages a Mailcow-like app and runs a
// connector image.
type fakeApps struct {
	releases []vulnerabilities.AppRelease
	plugin   vulnerabilities.PluginImages
}

func (f *fakeApps) Apps(context.Context) ([]vulnerabilities.AppSpec, error) {
	return []vulnerabilities.AppSpec{{Plugin: "wemanageit.mailcow", PluginName: "Mailcow", Connection: "c1", ID: "mailcow", Label: "Mailcow", Project: "mailcow*", Images: []string{"ghcr.io/mailcow/*"}}}, nil
}

func (f *fakeApps) Releases(_ context.Context, a vulnerabilities.AppSpec, _, project string, services map[string]string) (string, []vulnerabilities.AppRelease, error) {
	if project != "mailcowdockerized" || services["dovecot-mailcow"] == "" {
		return "", nil, fmt.Errorf("unexpected project %s %v", project, services)
	}
	return "2025-03", f.releases, nil
}

func (f *fakeApps) PrepareAppUpdate(context.Context, vulnerabilities.AppSpec, string, string, string) (jobs.Prepared, error) {
	return jobs.Prepared{}, errors.New("Mailcow is updated through its stack here")
}

func (f *fakeApps) Images(context.Context) ([]vulnerabilities.PluginImages, error) {
	return []vulnerabilities.PluginImages{f.plugin}, nil
}

func (f *fakeApps) PrepareCatalogUpdate(_ context.Context, plugin, source, version, digest, actor string) (jobs.Prepared, error) {
	if plugin != "example.connector" || source != "official" || version != "1.1.0" || digest != "manifest-digest" || actor != "stack-admin" {
		return jobs.Prepared{}, fmt.Errorf("unexpected update %s %s %s %s %s", plugin, source, version, digest, actor)
	}
	return jobs.Prepare("test.plugin-update", "plugin:"+plugin, "Update "+plugin, struct{ Version string }{version})
}

// TestVulnerabilityStackFixes fixes findings through what owns each image:
// a saved stack's Compose file (with a rollback that restores it), a merge
// request to the repository that owns a stack (verified once it runs), a
// release of an app a plugin manages (all its images together, not their
// own newer tags), and a newer catalog version of the plugin that runs an
// image.
func TestVulnerabilityStackFixes(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	dir := t.TempDir()
	image := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	shopOld, shopNew, apiOld, apiNew := image("a"), image("b"), image("c"), image("d")
	doveOld, doveNew, postOld, postNew, connOld, connNew := image("e"), image("f"), image("1"), image("2"), image("3"), image("4")
	web := &fakeImages{exports: map[string]int{}, tags: map[string]string{},
		names: map[string]string{shopOld: "ghcr.io/team/web:1.27.1", apiOld: "ghcr.io/team/api:2.0.1", doveOld: "ghcr.io/mailcow/dovecot:2.3.21-1",
			postOld: "ghcr.io/mailcow/postfix:1.74", connOld: "ghcr.io/example/connector:2.4.1"},
		images: map[string][]string{
			shopOld: {"openssl@3.0.9-1", "web@1"},
			apiOld:  {"openssl@3.0.9-1", "api@2"},
			doveOld: {"openssl@3.0.9-1", "dovecot@2.3.21"},
			postOld: {"busybox@1.36.0", "postfix@1.74"},
			connOld: {"openssl@3.0.9-1", "connector@2.4.1"},
		}}
	compose := func(project, service string) map[string]string {
		return map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": service}
	}
	web.containers = []map[string]any{
		{"Id": strings.Repeat("1", 64), "Names": []string{"/shop-web-1"}, "Image": "ghcr.io/team/web:1.27.1", "ImageID": shopOld, "State": "running", "Labels": compose("shop", "web")},
		{"Id": strings.Repeat("2", 64), "Names": []string{"/infra-api-1"}, "Image": "ghcr.io/team/api:2.0.1", "ImageID": apiOld, "State": "running", "Labels": compose("infra", "api")},
		{"Id": strings.Repeat("3", 64), "Names": []string{"/mail-dovecot-1"}, "Image": "ghcr.io/mailcow/dovecot:2.3.21-1", "ImageID": doveOld, "State": "running", "Labels": compose("mailcowdockerized", "dovecot-mailcow")},
		{"Id": strings.Repeat("4", 64), "Names": []string{"/mail-postfix-1"}, "Image": "ghcr.io/mailcow/postfix:1.74", "ImageID": postOld, "State": "running", "Labels": compose("mailcowdockerized", "postfix-mailcow")},
		{"Id": strings.Repeat("5", 64), "Names": []string{"/connector"}, "Image": "ghcr.io/example/connector:2.4.1", "ImageID": connOld, "State": "running"},
	}
	byLabels := func(project, service string) map[string]any {
		for _, c := range web.containers {
			if l, _ := c["Labels"].(map[string]string); l["com.docker.compose.project"] == project && l["com.docker.compose.service"] == service {
				return c
			}
		}
		return nil
	}
	byName := func(name string) map[string]any {
		for _, c := range web.containers {
			if c["Names"].([]string)[0] == "/"+name {
				return c
			}
		}
		return nil
	}
	engine := httptest.NewTLSServer(web)
	defer engine.Close()
	type remote struct {
		digest, id string
		packages   []string
	}
	current := "sha256:" + strings.Repeat("d", 64)
	registry := map[string]remote{
		"ghcr.io/team/web:1.27.4":          {"sha256:" + strings.Repeat("7", 64), shopNew, []string{"openssl@3.0.11-1~deb12u2", "web@1"}},
		"ghcr.io/team/api:2.0.3":           {"sha256:" + strings.Repeat("6", 64), apiNew, []string{"openssl@3.0.11-1~deb12u2", "api@2"}},
		"ghcr.io/mailcow/dovecot:2.3.21-2": {"sha256:" + strings.Repeat("5", 64), doveNew, []string{"openssl@3.0.11-1~deb12u2", "dovecot@2.3.21"}},
		"ghcr.io/mailcow/postfix:1.75":     {"sha256:" + strings.Repeat("4", 64), postNew, []string{"busybox@1.36.1-r1", "postfix@1.75"}},
		"ghcr.io/mailcow/sogo:5.12":        {"sha256:" + strings.Repeat("3", 64), image("9"), []string{"sogo@5.12"}},
		"ghcr.io/example/connector:2.4.2":  {"sha256:" + strings.Repeat("2", 64), connNew, []string{"openssl@3.0.11-1~deb12u2", "connector@2.4.2"}},
		"ghcr.io/example/connector:2.4.3":  {"sha256:" + strings.Repeat("1", 64), image("8"), []string{"openssl@3.0.11-1~deb12u2"}},
		"ghcr.io/mailcow/dovecot:2.3.21-9": {"sha256:" + strings.Repeat("0", 64), image("7"), []string{"openssl@3.0.11-1~deb12u2"}},
	}
	byDigest := func(ref string) (remote, bool) {
		name, digest, _ := strings.Cut(ref, "@")
		for tag, r := range registry {
			if strings.HasPrefix(tag, name+":") && r.digest == digest {
				return r, true
			}
		}
		return remote{}, false
	}

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "stackfixes_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{12}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	app.Vulns.Scanner = &fakeScanner{updated: time.Now(), advisories: map[string][]vulnscan.Finding{
		"openssl": {{Advisory: "CVE-2023-5363", Fixed: "3.0.11-1~deb12u2", Status: "fixed", Severity: "HIGH", Score: 7.5, Ecosystem: "debian"}},
		"busybox": {{Advisory: "CVE-2022-48174", Fixed: "1.36.1-r1", Status: "fixed", Severity: "CRITICAL", Score: 9.8, Ecosystem: "alpine"}},
	}}
	app.Vulns.Dir = filepath.Join(dir, "work")
	var mu sync.Mutex
	unhealthy := false
	app.Vulns.RemoteDigest = func(_ context.Context, _, ref string) (string, error) {
		if r, ok := registry[ref]; ok {
			return r.digest, nil
		}
		return current, nil
	}
	app.Vulns.RemoteTags = func(_ context.Context, _, ref string) ([]string, error) {
		name, _, _ := strings.Cut(ref, ":")
		tags := []string{}
		for tag := range registry {
			if n, t, _ := strings.Cut(tag, ":"); n == name {
				tags = append(tags, t)
			}
		}
		return tags, nil
	}
	app.Vulns.Pull = func(_ context.Context, _, ref string, _ io.Writer) error {
		r, ok := byDigest(ref)
		if !ok {
			return fmt.Errorf("manifest unknown: %s", ref)
		}
		web.mu.Lock()
		defer web.mu.Unlock()
		web.images[r.id], web.tags[ref] = r.packages, r.id
		return nil
	}
	// Saved stacks, one of them owned by a repository.
	stacks := map[string]*vulnerabilities.StackFile{
		"shop":              {ID: platform.ID(), Name: "shop", Definition: "services:\n  web:\n    image: ghcr.io/team/web:1.27.1\n    ports: [\"80:80\"]\n", Version: 3},
		"infra":             {ID: platform.ID(), Name: "infra", Definition: "services:\n  api:\n    image: ghcr.io/team/api:2.0.1\n", Version: 1, Owner: &vulnerabilities.GitOwner{Kind: "repository", RepositoryID: "repo-1", Repository: "infra", Path: "stacks/infra/compose.yaml"}},
		"mailcowdockerized": {ID: platform.ID(), Name: "mailcowdockerized", Definition: "services:\n  dovecot-mailcow:\n    image: ghcr.io/mailcow/dovecot:2.3.21-1\n  postfix-mailcow:\n    image: ghcr.io/mailcow/postfix:1.74\n  sogo-mailcow:\n    image: ghcr.io/mailcow/sogo:5.11\n", Version: 7},
	}
	saves := []string{}
	app.Vulns.Stack = func(_ context.Context, _, project string) (vulnerabilities.StackFile, error) {
		mu.Lock()
		defer mu.Unlock()
		if s := stacks[project]; s != nil {
			return *s, nil
		}
		return vulnerabilities.StackFile{}, errors.New(project + " is not a saved stack")
	}
	app.Vulns.SaveStack = func(_ context.Context, id string, version int, definition string, actor platform.User) error {
		mu.Lock()
		defer mu.Unlock()
		for _, s := range stacks {
			if s.ID == id {
				if s.Version != version {
					return errors.New("Stack changed")
				}
				s.Definition, s.Version = definition, version+1
				saves = append(saves, s.Name+" by "+actor.Username)
				return nil
			}
		}
		return errors.New("no stack")
	}
	app.Vulns.Redeploy = func(_ context.Context, _ environments.Environment, target vulnerabilities.Target, pull bool, _ io.Writer) error {
		mu.Lock()
		var definition, project string
		for _, s := range stacks {
			if s.ID == target.StackID {
				definition, project = s.Definition, s.Name
			}
		}
		mu.Unlock()
		var doc struct {
			Services map[string]struct{ Image string }
		}
		if err := yaml.Unmarshal([]byte(definition), &doc); err != nil || project == "" {
			return fmt.Errorf("bad stack %s", target.StackID)
		}
		web.mu.Lock()
		defer web.mu.Unlock()
		for _, service := range target.Services {
			c := byLabels(project, service)
			ref := doc.Services[service].Image
			if c == nil {
				continue
			}
			c["Image"] = ref
			if pull {
				c["ImageID"] = registry[ref].id
				web.images[registry[ref].id] = registry[ref].packages
				if unhealthy {
					c["Health"] = "unhealthy"
				}
			} else {
				c["ImageID"], c["Health"] = web.tags[ref], "healthy"
			}
		}
		return nil
	}
	startLeader(t, app)
	app.Vulns.ReplaceImage = func(context.Context, string, string, string, bool, io.Writer) (string, string, error) {
		return "", "", errors.New("these containers are updated through what owns them")
	}
	gitFile := "services:\n  api:\n    image: ghcr.io/team/api:2.0.1 # pinned\n"
	var proposed struct {
		branch, title string
		files         map[string][]byte
	}
	app.Vulns.ReadGitFile = func(_ context.Context, repo, path string) ([]byte, error) {
		if repo != "repo-1" || path != "stacks/infra/compose.yaml" {
			return nil, errors.New("no such file")
		}
		return []byte(gitFile), nil
	}
	app.Vulns.ProposeGit = func(_ context.Context, repo, branch string, files map[string][]byte, title, _ string) (vulnerabilities.GitChange, error) {
		proposed.branch, proposed.title, proposed.files = branch, title, files
		return vulnerabilities.GitChange{Branch: branch, Commit: strings.Repeat("c", 40), URL: "https://git.example/team/infra/-/merge_requests/9", Request: true}, nil
	}
	apps := &fakeApps{
		releases: []vulnerabilities.AppRelease{
			{Version: "2024-11", Images: map[string]string{"dovecot-mailcow": "ghcr.io/mailcow/dovecot:2.3.20-1"}},
			{Version: "2025-09", Security: true, URL: "https://github.com/mailcow/mailcow-dockerized/releases/tag/2025-09", Images: map[string]string{
				"dovecot-mailcow": "ghcr.io/mailcow/dovecot:2.3.21-2", "postfix-mailcow": "ghcr.io/mailcow/postfix:1.75", "sogo-mailcow": "ghcr.io/mailcow/sogo:5.12"}},
		},
		plugin: vulnerabilities.PluginImages{Plugin: "example.connector", Name: "Connector", Version: "1.0.0", Images: map[string]string{"connector": "ghcr.io/example/connector:2.4.1"},
			Offer: &vulnerabilities.PluginOffer{Version: "1.1.0", Digest: "manifest-digest", Source: "official", Images: map[string]string{"connector": "ghcr.io/example/connector:2.4.2"}}},
	}
	app.Vulns.Apps = apps
	// The plugin's update deploys its new image.
	app.Jobs.Handle("test.plugin-update", func(context.Context, json.RawMessage, io.Writer) error {
		web.mu.Lock()
		defer web.mu.Unlock()
		c := byName("connector")
		c["Image"], c["ImageID"] = "ghcr.io/example/connector:2.4.2", connNew
		web.images[connNew] = registry["ghcr.io/example/connector:2.4.2"].packages
		return nil
	})
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() { stopWorker(); <-workerDone }()

	client := func() *http.Client { jar, _ := cookiejar.New(nil); return &http.Client{Jar: jar} }
	admin := client()
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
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
			json.Unmarshal(call("GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "stack-admin", "password": "stack-long-password", "setupToken": "setup"}, 200)
	cert := engine.TLS.Certificates[0]
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	keyDER, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	server := id(call("POST", "/api/environments", map[string]any{"name": "apps", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": ca, "certificate": ca, "key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))}}, 200))
	var policy map[string]any
	json.Unmarshal(call("GET", "/api/vulnerabilities/policy", nil, 200), &policy)
	policy["remediation"] = map[string]any{"batchSize": 1, "failureLimit": 10, "healthSeconds": 5}
	call("PUT", "/api/vulnerabilities/policy", policy, 200)
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	state, output := wait(call("POST", "/api/vulnerabilities/candidates/check", map[string]any{"environmentId": server}, 202))
	if state != "succeeded" {
		t.Fatal(output)
	}
	type finding struct {
		ID, Advisory, Workflow, FixState string
		Artifact                         struct{ ID, Name string }
	}
	find := func(advisory, image string) finding {
		t.Helper()
		var page struct{ Items []finding }
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings?state=all&limit=500", nil, 200), &page)
		for _, f := range page.Items {
			if f.Advisory == advisory && f.Artifact.Name == image {
				return f
			}
		}
		t.Fatalf("%s in %s not found", advisory, image)
		return finding{}
	}
	sources := func(f finding) []string {
		var info struct {
			Candidates []struct {
				Source, Candidate string
				Detail            struct {
					App *struct{ Version string }
				}
			}
		}
		json.Unmarshal(call("GET", "/api/vulnerabilities/findings/"+f.ID+"/fixes", nil, 200), &info)
		out := []string{}
		for _, c := range info.Candidates {
			s := c.Source + " " + c.Candidate
			if c.Detail.App != nil {
				s += " " + c.Detail.App.Version
			}
			out = append(out, s)
		}
		slices.Sort(out)
		return out
	}
	// Mailcow's images follow Mailcow's releases (the newest), not their own
	// newer tags; the connector follows its plugin, not 2.4.3.
	if got := sources(find("CVE-2023-5363", "ghcr.io/mailcow/dovecot:2.3.21-1")); !slices.Equal(got, []string{"app-release ghcr.io/mailcow/dovecot:2.3.21-2 2025-09"}) {
		t.Fatalf("dovecot candidates %v\n%s", got, output)
	}
	if got := sources(find("CVE-2023-5363", "ghcr.io/example/connector:2.4.1")); !slices.Equal(got, []string{"plugin-version ghcr.io/example/connector:2.4.2"}) {
		t.Fatalf("connector candidates %v", got)
	}
	if got := sources(find("CVE-2023-5363", "ghcr.io/team/web:1.27.1")); !slices.Equal(got, []string{"image-tag ghcr.io/team/web:1.27.4"}) {
		t.Fatalf("web candidates %v", got)
	}

	type change struct{ Kind, Target, Repository, Path string }
	type plan struct {
		ID    string
		Items []struct {
			Action, Target string
			Artifacts      []string
			Findings       []struct{ ID string }
			Changes        []change
		}
	}
	generate := func(filter map[string]any) plan {
		var p plan
		json.Unmarshal(call("POST", "/api/vulnerabilities/plans", map[string]any{"name": "Fix apps", "filter": filter}, 200), &p)
		call("PUT", "/api/vulnerabilities/plans/"+p.ID+"/review", map[string]any{}, 200)
		return p
	}
	type step struct {
		Action, Target, Status, Detail string
		Rollback                       struct{ Result string }
	}
	runPlan := func(p plan) []step {
		t.Helper()
		state, output := wait(call("POST", "/api/vulnerabilities/plans/"+p.ID+"/runs", map[string]any{"when": "now"}, 202))
		var runs []struct{ Steps []step }
		json.Unmarshal(call("GET", "/api/vulnerabilities/runs?plan="+p.ID, nil, 200), &runs)
		t.Logf("%s\n%s", state, output)
		return runs[0].Steps
	}

	// The shop stack turns unhealthy: its Compose file is restored and the
	// previous image runs again, without pulling.
	unhealthy = true
	shop := generate(map[string]any{"artifact": find("CVE-2023-5363", "ghcr.io/team/web:1.27.1").Artifact.ID})
	if len(shop.Items) != 1 || shop.Items[0].Action != "update-image" || len(shop.Items[0].Changes) != 1 || shop.Items[0].Changes[0].Kind != "stack" {
		t.Fatalf("shop plan %+v", shop.Items)
	}
	if steps := runPlan(shop); steps[0].Status != "rolled-back" || steps[0].Rollback.Result != "Restored the previous images" {
		t.Fatalf("shop rollback %+v", steps)
	}
	if s := stacks["shop"]; !strings.Contains(s.Definition, "web:1.27.1") || s.Version != 5 || byName("shop-web-1")["ImageID"] != shopOld {
		t.Fatalf("shop not restored: %+v %v", s, byName("shop-web-1"))
	}
	unhealthy = false

	// Everything at once.
	all := generate(map[string]any{"environment": server})
	kinds := []string{}
	for _, item := range all.Items {
		for _, c := range item.Changes {
			kinds = append(kinds, fmt.Sprintf("%s %s %s %d", item.Action, c.Kind, c.Target, len(item.Findings)))
		}
	}
	slices.Sort(kinds)
	if want := []string{"update-image git infra 1", "update-image plugin Connector 1", "update-image stack mailcowdockerized 2", "update-image stack shop 1"}; !slices.Equal(kinds, want) {
		t.Fatalf("plan %q", kinds)
	}
	steps := runPlan(all)
	statuses := []string{}
	for _, s := range steps {
		statuses = append(statuses, s.Status)
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []string{"proposed", "succeeded", "succeeded", "succeeded"}) {
		t.Fatalf("steps %+v", steps)
	}
	// The shop stack's file changed and its new image runs.
	if s := stacks["shop"]; !strings.Contains(s.Definition, "image: ghcr.io/team/web:1.27.4\n    ports") || byName("shop-web-1")["ImageID"] != shopNew {
		t.Fatalf("shop %+v", s)
	}
	// The whole Mailcow release, sogo included, in one change.
	if s := stacks["mailcowdockerized"]; !strings.Contains(s.Definition, "dovecot:2.3.21-2") || !strings.Contains(s.Definition, "postfix:1.75") || !strings.Contains(s.Definition, "sogo:5.12") {
		t.Fatalf("mailcow %s", s.Definition)
	}
	if byName("mail-dovecot-1")["ImageID"] != doveNew || byName("mail-postfix-1")["ImageID"] != postNew || byName("connector")["ImageID"] != connNew {
		t.Fatal("not updated")
	}
	for _, f := range []finding{find("CVE-2023-5363", "ghcr.io/team/web:1.27.1"), find("CVE-2023-5363", "ghcr.io/mailcow/dovecot:2.3.21-1"), find("CVE-2022-48174", "ghcr.io/mailcow/postfix:1.74"), find("CVE-2023-5363", "ghcr.io/example/connector:2.4.1")} {
		if f.Workflow != "verified" {
			t.Fatalf("%+v", f)
		}
	}
	// The repository-owned stack got a merge request, not a direct change.
	if stacks["infra"].Version != 1 || !strings.HasPrefix(proposed.branch, "wmi/patch/") || string(proposed.files["stacks/infra/compose.yaml"]) != "services:\n  api:\n    image: ghcr.io/team/api:2.0.3 # pinned\n" || !strings.Contains(proposed.title, "CVE-2023-5363") {
		t.Fatalf("proposed %+v", proposed)
	}
	infra := find("CVE-2023-5363", "ghcr.io/team/api:2.0.1")
	if infra.Workflow != "fix_pending" {
		t.Fatalf("infra %+v", infra)
	}
	// Merged and applied: the next scan verifies it, naming the request.
	web.mu.Lock()
	byName("infra-api-1")["Image"], byName("infra-api-1")["ImageID"] = "ghcr.io/team/api:2.0.3", apiNew
	web.images[apiNew] = registry["ghcr.io/team/api:2.0.3"].packages
	web.mu.Unlock()
	if state, output := wait(call("POST", "/api/vulnerabilities/scan", map[string]any{"environmentId": server}, 202)); state != "succeeded" {
		t.Fatal(output)
	}
	var detail struct {
		Workflow string
		Events   []struct{ Kind, Detail string }
	}
	json.Unmarshal(call("GET", "/api/vulnerabilities/findings/"+infra.ID, nil, 200), &detail)
	verified := false
	for _, e := range detail.Events {
		verified = verified || (e.Kind == "verified" && strings.Contains(e.Detail, "merge_requests/9"))
	}
	if detail.Workflow != "verified" || !verified {
		t.Fatalf("infra after merge %+v", detail)
	}
	if !slices.Contains(saves, "shop by stack-admin") {
		t.Fatalf("saves %v", saves)
	}
}
