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
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestImageUpdates covers image update monitoring: a check against a TLS
// engine and a private registry, recorded states, notifications, automatic
// container and stack updates with an excluded service, deduplication, the
// scheduled check, a Procedure step, update-now, the summary and access.
func TestImageUpdates(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Registry: web and db have moved on, api is current.
	old, fresh := "sha256:"+strings.Repeat("1", 64), "sha256:"+strings.Repeat("2", 64)
	registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); !ok || user != "robot" || pass != "s3cret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/v2/team/web/manifests/1", "/v2/team/db/manifests/1":
			w.Header().Set("Docker-Content-Digest", fresh)
		case "/v2/team/api/manifests/1":
			w.Header().Set("Docker-Content-Digest", old)
		default:
			w.WriteHeader(404)
		}
	}))
	defer registry.Close()
	host := strings.TrimPrefix(registry.URL, "https://")
	registryCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: registry.Certificate().Raw}))

	// Engine: a standalone container, a Compose project and a local build.
	webID, apiID, dbID, buildID := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	// web runs webImage; with breakWeb, a pulled update turns it unhealthy
	// and a redeploy without pulling (the rollback) brings it back.
	var mu sync.Mutex
	webImage, webHealth, breakWeb, tagged := webID, "", false, []string{}
	compose := func(service string) string {
		return fmt.Sprintf(`{"com.docker.compose.project":"shop","com.docker.compose.service":"%s"}`, service)
	}
	containersJSON := fmt.Sprintf(`[
{"Id":"%[1]s","Names":["/web"],"Image":"%[5]s/team/web:1","ImageID":"sha256:%[1]s","State":"running","Labels":{},"Mounts":[{"Type":"volume","Name":"webdata","Source":"/var/lib/docker/volumes/webdata/_data","Destination":"/srv/data"}]},
{"Id":"%[2]s","Names":["/shop-api-1"],"Image":"%[5]s/team/api:1","ImageID":"sha256:%[2]s","State":"running","Labels":%[6]s},
{"Id":"%[3]s","Names":["/shop-db-1"],"Image":"%[5]s/team/db:1","ImageID":"sha256:%[3]s","State":"running","Labels":%[7]s},
{"Id":"%[3]s0","Names":["/shop-cache-1"],"Image":"%[5]s/team/db:1","ImageID":"sha256:%[3]s","State":"running","Labels":%[8]s},
{"Id":"%[4]s","Names":["/builder"],"Image":"local-build:dev","ImageID":"sha256:%[4]s","State":"running","Labels":{}},
{"Id":"%[4]s0","Names":["/pinned"],"Image":"%[5]s/team/web@%[9]s","ImageID":"sha256:%[1]s","State":"running","Labels":{}}]`,
		webID, apiID, dbID, buildID, host, compose("api"), compose("db"), compose("cache"), old)
	imagesJSON := fmt.Sprintf(`[
{"Id":"sha256:%[1]s","RepoTags":["%[5]s/team/web:1"],"RepoDigests":["%[5]s/team/web@%[6]s"],"Created":1,"Size":1},
{"Id":"sha256:%[2]s","RepoTags":["%[5]s/team/api:1"],"RepoDigests":["%[5]s/team/api@%[6]s"],"Created":1,"Size":1},
{"Id":"sha256:%[3]s","RepoTags":["%[5]s/team/db:1"],"RepoDigests":["%[5]s/team/db@%[6]s"],"Created":1,"Size":1},
{"Id":"sha256:%[4]s","RepoTags":["local-build:dev"],"RepoDigests":[],"Created":1,"Size":1}]`, webID, apiID, dbID, buildID, host, old)
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch path := strings.TrimPrefix(r.URL.Path, "/v1.47"); path {
		case "/version":
			fmt.Fprint(w, `{"ApiVersion":"1.47"}`)
		case "/containers/json":
			if strings.Contains(r.URL.RawQuery, "filters") {
				fmt.Fprintf(w, `[{"Id":"%s","Names":["/web"]}]`, webID)
				return
			}
			fmt.Fprint(w, containersJSON)
		case "/images/json":
			fmt.Fprint(w, imagesJSON)
		case "/volumes":
			fmt.Fprint(w, `{"Volumes":[{"Name":"webdata","Driver":"local","Mountpoint":"/var/lib/docker/volumes/webdata/_data"}]}`)
		case "/containers/" + webID + "/json", "/containers/web/json":
			mu.Lock()
			image, health := webImage, webHealth
			mu.Unlock()
			fmt.Fprintf(w, `{"Id":"%s","Name":"/web","Image":"sha256:%s","Config":{"Image":"%s/team/web:1","Env":["MODE=prod"],"Cmd":["serve"],"Labels":{}},"HostConfig":{"NetworkMode":"bridge","RestartPolicy":{"Name":"always"}},"State":{"Running":true%s},"Mounts":[{"Type":"volume","Name":"webdata","Source":"/var/lib/docker/volumes/webdata/_data","Destination":"/srv/data","RW":true}],"NetworkSettings":{"Networks":{"bridge":{}}}}`, webID, image, host, health)
		case "/images/sha256:" + webID + "/tag":
			mu.Lock()
			tagged = append(tagged, r.URL.RawQuery)
			mu.Unlock()
			w.WriteHeader(201)
		default:
			w.WriteHeader(404)
			fmt.Fprint(w, `{"message":"not found"}`)
		}
	}))
	defer engine.Close()
	cert := engine.TLS.Certificates[0]
	der, _ := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	engineCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	engineKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	// Notification receiver.
	var notifications []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		notifications = append(notifications, string(b))
		mu.Unlock()
	}))
	defer receiver.Close()

	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "updates_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{5}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	// Redeploys are captured instead of run.
	captured := map[string][]string{}
	for _, kind := range []string{"container.replace", "compose.deploy"} {
		app.Jobs.Handle(kind, func(ctx context.Context, raw json.RawMessage, out io.Writer) error {
			mu.Lock()
			captured[kind] = append(captured[kind], string(raw))
			if kind == "container.replace" && breakWeb {
				if strings.Contains(string(raw), `"pull":true`) {
					webImage, webHealth = strings.Repeat("e", 64), `,"Health":{"Status":"unhealthy"}`
				} else {
					webImage, webHealth = webID, ""
				}
			}
			mu.Unlock()
			return nil
		})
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
	admin, viewer := client(), client()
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
	wait := func(job string) (string, string) {
		t.Helper()
		for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var j struct{ State, Output string }
			json.Unmarshal(call(admin, "GET", "/api/jobs/"+job, nil, 200), &j)
			if j.State == "succeeded" || j.State == "failed" || j.State == "cancelled" {
				return j.State, j.Output
			}
		}
		t.Fatal("job did not finish")
		return "", ""
	}
	call(admin, "POST", "/api/auth/setup", map[string]string{"username": "updates-admin", "password": "updates-long-password", "setupToken": "setup"}, 200)
	call(admin, "POST", "/api/users", map[string]string{"username": "updates-viewer", "password": "updates-viewer-password", "role": "viewer"}, 201)
	call(viewer, "POST", "/api/auth/login", map[string]string{"username": "updates-viewer", "password": "updates-viewer-password"}, 200)
	env := id(call(admin, "POST", "/api/environments", map[string]any{"name": "production", "endpoint": engine.URL, "tags": []string{}, "tls": map[string]string{"ca": engineCA, "certificate": engineCA, "key": engineKey}}, 200))
	call(admin, "POST", "/api/registries", map[string]any{"name": "Fixture", "provider": "custom", "address": host, "username": "robot", "secret": "s3cret", "ca": registryCA}, 200)
	stack := id(call(admin, "POST", "/api/stacks", map[string]any{"environmentId": env, "name": "shop", "definition": "services:\n  api:\n    image: " + host + "/team/api:1\n  db:\n    image: " + host + "/team/db:1\n  cache:\n    image: " + host + "/team/db:1\n"}, 200))

	// Settings: on by default; validation and versions.
	var overview struct {
		Settings struct {
			Enabled         bool
			IntervalMinutes int
			Notify          bool
			Version         int
			HealthSeconds   int
		}
		Images []struct {
			Image, State, RemoteDigest string
			Containers, Outdated       []string
			Targets                    []struct{ Kind, ID, Name string }
			Pinning                    struct{ Kind, Risk, Pinned string }
		}
		Risky     int
		Policies  []struct{ ID, Kind, TargetName string }
		Events    []struct{ Kind, Target, Outcome, Message, JobID string }
		Decisions []struct {
			ID, Kind, Target, Reason, Decision, DecidedBy string
			Containers                                    []struct{ Name, ImageID string }
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	if !overview.Settings.Enabled || overview.Settings.IntervalMinutes != 360 || overview.Settings.Notify || overview.Settings.HealthSeconds != 60 {
		t.Fatalf("default settings %+v", overview.Settings)
	}
	version := overview.Settings.Version
	call(viewer, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 60, "version": version}, 403)
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 5, "version": version}, 400)
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 60, "notifyUrl": "ftp://x", "version": version}, 400)
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 60, "healthSeconds": 1801, "version": version}, 400)
	// Updated containers are watched for 2 seconds before an update is kept.
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 60, "notifyUrl": receiver.URL, "healthSeconds": 2, "version": version}, 200)
	call(admin, "PUT", "/api/image-updates/settings", map[string]any{"enabled": true, "intervalMinutes": 60, "version": version}, 409)
	if listed := call(viewer, "GET", "/api/image-updates", nil, 200); bytes.Contains(listed, []byte(receiver.URL)) {
		t.Fatal("notification address listed")
	}

	// Automatic updates for the standalone container and the stack, except cache.
	call(viewer, "PUT", "/api/image-updates/policies", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 403)
	call(admin, "PUT", "/api/image-updates/policies", map[string]any{"kind": "stack", "target": platform.ID()}, 400)
	call(admin, "PUT", "/api/image-updates/policies", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 200)
	call(admin, "PUT", "/api/image-updates/policies", map[string]any{"kind": "stack", "target": stack, "excluded": []string{"cache"}}, 200)

	// A check finds updates, notifies once and queues the automatic updates.
	call(viewer, "POST", "/api/image-updates/check", nil, 403)
	state, output := wait(id(call(admin, "POST", "/api/image-updates/check", map[string]any{"apply": true}, 202)))
	for _, want := range []string{"update available for " + host + "/team/web:1 (web)", "cache in shop is excluded", "queued an automatic update of shop (db)", "queued an automatic update of web", "Sent a notification about 2 update(s)", "2 image(s) with updates, 2 newly found, 2 automatic update(s) queued"} {
		if state != "succeeded" || !strings.Contains(output, want) {
			t.Fatalf("check %s lacks %q:\n%s", state, want, output)
		}
	}
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	states := map[string]string{}
	for _, img := range overview.Images {
		states[strings.TrimPrefix(img.Image, host+"/")] = img.State + ":" + strings.Join(img.Outdated, ",")
	}
	for _, img := range overview.Images {
		if strings.HasSuffix(img.Image, "team/db:1") && (len(img.Targets) != 1 || img.Targets[0].Kind != "stack" || img.Targets[0].ID != stack) {
			t.Fatalf("db targets %+v", img.Targets)
		}
		if strings.HasSuffix(img.Image, "team/web:1") && (len(img.Targets) != 1 || img.Targets[0].Kind != "container" || img.Targets[0].Name != "web") {
			t.Fatalf("web targets %+v", img.Targets)
		}
	}
	if states["team/web:1"] != "available:web" || states["team/api:1"] != "current:" || states["team/db:1"] != "available:shop-db-1,shop-cache-1" || states["local-build:dev"] != "local:" || len(states) != 4 {
		t.Fatalf("states %v", states)
	}
	// Major-only and channel tags float: each is flagged, with the
	// reference pinned to the registry digest when there is one.
	for _, img := range overview.Images {
		if img.Pinning.Kind != "floating" || img.Pinning.Risk == "" {
			t.Fatalf("pinning of %s: %+v", img.Image, img.Pinning)
		}
		if img.RemoteDigest != "" && img.Pinning.Pinned != img.Image+"@"+img.RemoteDigest {
			t.Fatalf("pinned %s: %+v", img.Image, img.Pinning)
		}
	}
	if overview.Risky != 4 {
		t.Fatalf("risky %d", overview.Risky)
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		mu.Lock()
		n := len(captured["container.replace"]) + len(captured["compose.deploy"])
		mu.Unlock()
		if n == 2 {
			break
		}
	}
	mu.Lock()
	if len(notifications) != 1 || !strings.Contains(notifications[0], "found 2 image update(s)") || !strings.Contains(notifications[0], `"image":"`+host+`/team/db:1"`) {
		t.Fatalf("notifications %v", notifications)
	}
	if len(captured["container.replace"]) != 1 || !strings.Contains(captured["container.replace"][0], `"pull":true`) || !strings.Contains(captured["container.replace"][0], `MODE=prod`) {
		t.Fatalf("container update %v", captured["container.replace"])
	}
	if len(captured["compose.deploy"]) != 1 || !strings.Contains(captured["compose.deploy"][0], `"services":["db"]`) || !strings.Contains(captured["compose.deploy"][0], `"pull":true`) {
		t.Fatalf("stack update %v", captured["compose.deploy"])
	}
	mu.Unlock()

	// The same digests are not updated or notified twice.
	state, output = wait(id(call(admin, "POST", "/api/image-updates/check", map[string]any{"apply": true, "environmentId": env}, 202)))
	if state != "succeeded" || !strings.Contains(output, "0 newly found, 0 automatic update(s) queued") {
		t.Fatalf("second check %s:\n%s", state, output)
	}

	// The scheduled check runs when due, as the administrator who saved the settings.
	if _, err = db.Exec(ctx, `UPDATE image_update_settings SET next_run=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	runCtx, stopRun := context.WithTimeout(ctx, 300*time.Millisecond)
	app.Updates.Run(runCtx, time.Hour)
	stopRun()
	var scheduled string
	if err = db.QueryRow(ctx, `SELECT id::text FROM jobs WHERE kind='updates.check' AND label='Scheduled image update check' AND actor='updates-admin'`).Scan(&scheduled); err != nil {
		t.Fatalf("scheduled check: %v", err)
	}
	if state, output = wait(scheduled); state != "succeeded" {
		t.Fatalf("scheduled %s: %s", state, output)
	}
	var next time.Time
	db.QueryRow(ctx, `SELECT next_run FROM image_update_settings`).Scan(&next)
	if time.Until(next) < 50*time.Minute {
		t.Fatalf("next run %v", next)
	}

	// A Procedure step checks an environment.
	var p struct {
		ID      string
		Version int
	}
	json.Unmarshal(call(admin, "POST", "/api/procedures", map[string]any{"name": "Update images", "description": "", "stages": []map[string]any{{"name": "Check", "steps": []map[string]any{{"action": "image.updates", "targets": []string{env}, "tags": []string{}}}}}}, 200), &p)
	if p.Version == 0 {
		p.Version = 1
	}
	if state, output = wait(id(call(admin, "POST", "/api/procedures/"+p.ID+"/run", map[string]int{"version": p.Version}, 202))); state != "succeeded" {
		t.Fatalf("procedure %s: %s", state, output)
	}

	// Update now deploys every service except the excluded ones, once the
	// automatic updates the checks queued (watched for health) are done.
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		var busy int
		db.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE state IN ('pending','running')`).Scan(&busy)
		if busy == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued updates did not finish")
		}
	}
	wait(id(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "stack", "target": stack}, 202)))
	mu.Lock()
	last := captured["compose.deploy"][len(captured["compose.deploy"])-1]
	mu.Unlock()
	if !strings.Contains(last, `"services":["api","db"]`) {
		t.Fatalf("update now %s", last)
	}

	// The dashboard counts images with updates.
	var summary struct {
		ImageUpdates struct{ Images, Containers int }
	}
	json.Unmarshal(call(viewer, "GET", "/api/summary", nil, 200), &summary)
	if summary.ImageUpdates.Images != 2 || summary.ImageUpdates.Containers != 3 {
		t.Fatalf("summary %+v", summary)
	}
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	outcomes := map[string]int{}
	for _, e := range overview.Events {
		outcomes[e.Outcome]++
	}
	if outcomes["found"] != 2 || outcomes["queued"] != 3 || outcomes["notified"] != 1 || len(overview.Policies) != 2 {
		t.Fatalf("events %v policies %+v", outcomes, overview.Policies)
	}
	call(admin, "DELETE", "/api/image-updates/policies/"+overview.Policies[0].ID, nil, 200)
	call(admin, "DELETE", "/api/image-updates/policies/"+overview.Policies[0].ID, nil, 404)

	// With the backup gate blocking, web's data is not backed up, so its
	// update waits; the stack's containers hold no data and update.
	var gate map[string]any
	json.Unmarshal(call(admin, "GET", "/api/backup-gate", nil, 200), &gate)
	gate["mode"] = "block"
	call(admin, "PUT", "/api/backup-gate", gate, 200)
	if msg := string(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 409)); !strings.Contains(msg, "No enabled policy backs it up") {
		t.Fatal(msg)
	}
	wait(id(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "stack", "target": stack}, 202)))
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	if overview.Events[0].Outcome != "updated" || overview.Events[1].Outcome != "queued" || overview.Events[2].Outcome != "blocked" || !strings.Contains(overview.Events[2].Message, "The backup gate blocks this update") {
		t.Fatalf("gate events %+v", overview.Events[:3])
	}

	// An update that leaves web unhealthy is rolled back to the previous
	// image; web could write to its volume, so a data decision is left and
	// holds back its updates until an administrator decides.
	json.Unmarshal(call(admin, "GET", "/api/backup-gate", nil, 200), &gate)
	gate["mode"] = "off"
	call(admin, "PUT", "/api/backup-gate", gate, 200)
	mu.Lock()
	breakWeb = true
	mu.Unlock()
	state, output = wait(id(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 202)))
	for _, want := range []string{"Before: web runs " + host + "/team/web:1 (aaaaaaaaaaaa)", "Not healthy: web is unhealthy", "Rolled back: the previous images run again", "A data decision is pending"} {
		if state != "failed" || !strings.Contains(output, want) {
			t.Fatalf("rollback %s lacks %q:\n%s", state, want, output)
		}
	}
	mu.Lock()
	if webImage != webID || len(tagged) != 1 || tagged[0] != "repo="+url.QueryEscape(host+"/team/web")+"&tag=1" || !strings.Contains(captured["container.replace"][len(captured["container.replace"])-1], `"pull":false`) {
		t.Fatalf("rollback image %s tagged %v", webImage, tagged)
	}
	breakWeb = false
	mu.Unlock()
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	if overview.Events[0].Outcome != "rolled-back" || !strings.Contains(overview.Events[0].Message, "web is unhealthy") || len(overview.Decisions) != 1 {
		t.Fatalf("rollback events %+v decisions %+v", overview.Events[:2], overview.Decisions)
	}
	d := overview.Decisions[0]
	if d.Decision != "" || d.Target != "web" || !strings.Contains(d.Reason, "write access to 1 volume") || len(d.Containers) != 1 || d.Containers[0].ImageID != "sha256:"+webID {
		t.Fatalf("decision %+v", d)
	}
	if msg := string(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 409)); !strings.Contains(msg, "data decision") {
		t.Fatal(msg)
	}
	call(viewer, "POST", "/api/image-updates/decisions/"+d.ID, map[string]string{"decision": "keep"}, 403)
	call(admin, "POST", "/api/image-updates/decisions/"+d.ID, map[string]string{"decision": "later"}, 400)
	call(admin, "POST", "/api/image-updates/decisions/"+platform.ID(), map[string]string{"decision": "keep"}, 404)
	call(admin, "POST", "/api/image-updates/decisions/"+d.ID, map[string]string{"decision": "restore", "note": "from last night"}, 200)
	call(admin, "POST", "/api/image-updates/decisions/"+d.ID, map[string]string{"decision": "keep"}, 409)
	json.Unmarshal(call(viewer, "GET", "/api/image-updates", nil, 200), &overview)
	if overview.Decisions[0].Decision != "restore" || overview.Decisions[0].DecidedBy != "updates-admin" || overview.Events[0].Outcome != "decided" || !strings.Contains(overview.Events[0].Message, "Restoring the data from the backup before") {
		t.Fatalf("decided %+v %+v", overview.Decisions, overview.Events[0])
	}
	// Decided, web updates again and stays healthy.
	if state, output = wait(id(call(admin, "POST", "/api/image-updates/apply", map[string]any{"kind": "container", "environmentId": env, "target": "web"}, 202))); state != "succeeded" || !strings.Contains(output, "Healthy: the update is kept") {
		t.Fatalf("after decision %s:\n%s", state, output)
	}
}
