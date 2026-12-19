package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/objectstore/fakestore"
	"wemanageit/internal/platform"
)

// TestFlowBinary runs file nodes through the whole server: a CSV fetched
// over HTTP, read into items, written as XLSX, zipped and unzipped and
// read back; downloads of a run's files and of pinned files, and only
// those; the file size limit on uploads; files of another workspace;
// the retention sweep after runs are pruned; and the store moved to an
// S3 Backup Repository.
func TestFlowBinary(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "binary_test_" + strings.ReplaceAll(platform.ID(), "-", "")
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
	vault, _ := platform.NewVault(bytes.Repeat([]byte{23}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	binDir := t.TempDir()
	app.Flows.BinaryDir = binDir
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Jobs.PollInterval = 50 * time.Millisecond
	startLeader(t, app)
	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan error, 1)
	go func() { workerDone <- app.Jobs.Run(workerCtx) }()
	defer func() {
		stopWorker()
		<-workerDone
	}()

	const report = "host,cpu\nweb01,41.5\ndb01,7\n"
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="report.csv"`)
		io.WriteString(w, report)
	}))
	defer source.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	do := func(method, p, contentType string, body io.Reader, want int) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, body)
		req.Header.Set("X-WMI-Request", "1")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return res, data
	}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		_, data := do(method, p, "application/json", reader, want)
		return data
	}
	id := func(b []byte) string {
		var v struct{ ID string }
		json.Unmarshal(b, &v)
		return v.ID
	}
	type fileRef struct {
		ID, MimeType, FileName string
		Size                   int64
	}
	type graphRun struct {
		State, CurrentJob string
		Result            json.RawMessage
	}
	wait := func(job string) graphRun {
		t.Helper()
		for deadline := time.Now().Add(2 * time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			var r graphRun
			req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/flow-runs/"+job, nil)
			if res, err := admin.Do(req); err == nil {
				json.NewDecoder(res.Body).Decode(&r)
				res.Body.Close()
			}
			if r.State == "succeeded" || r.State == "failed" {
				return r
			}
		}
		t.Fatalf("run %s did not finish", job)
		return graphRun{}
	}
	files := func(job, node string) []map[string]fileRef {
		t.Helper()
		var page struct {
			Items []struct{ Binary map[string]fileRef }
		}
		json.Unmarshal(call("GET", "/api/flow-runs/"+job+"/nodes/"+node, nil, 200), &page)
		var out []map[string]fileRef
		for _, it := range page.Items {
			out = append(out, it.Binary)
		}
		return out
	}
	upload := func(flow, name string, data []byte, want int) fileRef {
		t.Helper()
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		part, _ := mw.CreateFormFile("file", name)
		part.Write(data)
		mw.Close()
		_, body := do("POST", "/api/flows/"+flow+"/pinned-files", mw.FormDataContentType(), &b, want)
		var ref fileRef
		json.Unmarshal(body, &ref)
		return ref
	}
	simple := func(id, name, typ string, params map[string]any) map[string]any {
		return map[string]any{"id": id, "name": name, "type": typ, "position": []float64{0, 0}, "parameters": params}
	}
	edge := func(id, from, to string) map[string]any {
		return map[string]any{"id": id, "source": from, "target": to}
	}
	compact := func(b []byte) string {
		var out bytes.Buffer
		json.Compact(&out, b)
		return out.String()
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "binary-admin", "password": "binary-admin-password", "setupToken": "setup"}, 200)
	// HTTP Request may call the local source server.
	call("PUT", "/api/flows/settings", map[string]any{"privateHosts": []string{"127.0.0.1"}, "binary": map[string]any{"store": "local"}}, 200)

	pipeline := map[string]any{
		"nodes": []any{
			simple("start", "Start", "trigger.manual", nil),
			simple("fetch", "Fetch", "core.http", map[string]any{"method": "GET", "url": source.URL + "/report.csv", "responseFormat": "binary"}),
			simple("rows", "Rows", "core.extractFromFile", map[string]any{"format": "csv"}),
			simple("sheet", "Sheet", "core.convertToFile", map[string]any{"format": "xlsx", "fileName": "report.xlsx"}),
			simple("zip", "Zip", "core.compress", map[string]any{"format": "zip", "archiveName": "reports.zip"}),
			simple("unzip", "Unzip", "core.decompress", nil),
			simple("back", "Back", "core.extractFromFile", map[string]any{"format": "xlsx"}),
			simple("all", "All", "core.aggregate", map[string]any{"field": "values"}),
		},
		"edges": []any{edge("e1", "start", "fetch"), edge("e2", "fetch", "rows"), edge("e3", "rows", "sheet"), edge("e4", "sheet", "zip"),
			edge("e5", "zip", "unzip"), edge("e6", "unzip", "back"), edge("e7", "back", "all")},
	}
	flow := id(call("POST", "/api/flows", map[string]any{"name": "reports", "kind": "graph", "graph": pipeline}, 200))
	run := func() graphRun {
		t.Helper()
		var f struct{ Version int }
		json.Unmarshal(call("GET", "/api/flows/"+flow, nil, 200), &f)
		r := wait(id(call("POST", "/api/flows/"+flow+"/run", map[string]any{"version": f.Version, "input": map[string]any{}}, 202)))
		if r.State != "succeeded" {
			var j struct{ Output string }
			json.Unmarshal(call("GET", "/api/jobs/"+r.CurrentJob, nil, 200), &j)
			t.Fatalf("pipeline %s:\n%s", r.State, j.Output)
		}
		return r
	}
	r := run()
	var result struct{ Values []map[string]any }
	json.Unmarshal(r.Result, &result)
	if b, _ := json.Marshal(result.Values); string(b) != `[{"cpu":"41.5","host":"web01"},{"cpu":"7","host":"db01"}]` {
		t.Fatalf("result %s", r.Result)
	}
	fetched := files(r.CurrentJob, "fetch")[0]["data"]
	if fetched.FileName != "report.csv" || fetched.Size != int64(len(report)) || !strings.HasPrefix(fetched.MimeType, "text/csv") {
		t.Fatalf("fetched %+v", fetched)
	}
	zipped := files(r.CurrentJob, "zip")[0]["data"]
	unzipped := files(r.CurrentJob, "unzip")[0]
	if zipped.FileName != "reports.zip" || zipped.MimeType != "application/zip" || len(unzipped) != 1 || unzipped["file_0"].FileName != "report.xlsx" && unzipped["data"].FileName != "report.xlsx" {
		t.Fatalf("zip %+v unzip %+v", zipped, unzipped)
	}

	// Downloads are attachments; previews of text are plain text.
	res, body := do("GET", "/api/flow-runs/"+r.CurrentJob+"/files/"+fetched.ID, "", nil, 200)
	if string(body) != report || res.Header.Get("Content-Type") != "application/octet-stream" ||
		!strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download %v %q", res.Header, body)
	}
	res, _ = do("GET", "/api/flow-runs/"+r.CurrentJob+"/files/"+fetched.ID+"?inline=1", "", nil, 200)
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("preview %v", res.Header)
	}
	_, body = do("GET", "/api/flow-runs/"+r.CurrentJob+"/files/"+zipped.ID, "", nil, 200)
	if !bytes.HasPrefix(body, []byte("PK")) {
		t.Fatalf("zip %q", body[:min(len(body), 8)])
	}
	// Bytes on disk are encrypted.
	filepath.WalkDir(binDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); bytes.Contains(b, []byte("web01")) {
				t.Errorf("%s holds plain text", p)
			}
		}
		return nil
	})

	// A run's files only, by that run.
	r2 := run()
	call("GET", "/api/flow-runs/"+r2.CurrentJob+"/files/"+zipped.ID, nil, 404)
	call("GET", "/api/flow-runs/"+r.CurrentJob+"/files/"+platform.ID(), nil, 404)
	call("GET", "/api/flows/"+flow+"/pinned-files/"+zipped.ID, nil, 404)

	// Pinned files: uploads up to the file limit, kept by the Flow.
	call("PUT", "/api/flows/settings", map[string]any{"privateHosts": []string{"127.0.0.1"}, "binary": map[string]any{"store": "local", "maxFileMiB": 1}}, 200)
	at := upload(flow, "limit.bin", bytes.Repeat([]byte{7}, 1<<20), 200)
	upload(flow, "over.bin", bytes.Repeat([]byte{7}, 1<<20+1), 413)
	pinned := upload(flow, "hosts.txt", []byte("web01\n"), 200)
	if pinned.FileName != "hosts.txt" || pinned.Size != 6 || at.Size != 1<<20 {
		t.Fatalf("pinned %+v %+v", pinned, at)
	}
	if _, body = do("GET", "/api/flows/"+flow+"/pinned-files/"+pinned.ID, "", nil, 200); string(body) != "web01\n" {
		t.Fatalf("pinned file %q", body)
	}

	// Pinned data naming another workspace's file does not reach it.
	other := id(call("POST", "/api/workspaces", map[string]any{"name": "Other"}, 200))
	stolen := map[string]any{
		"nodes":   []any{simple("start", "Start", "trigger.manual", nil)},
		"edges":   []any{},
		"pinData": map[string]any{"start": []any{map[string]any{"json": map[string]any{}, "binary": map[string]any{"data": pinned}}}},
	}
	otherFlow := id(call("POST", "/api/flows", map[string]any{"name": "stolen", "kind": "graph", "workspaceId": other, "graph": stolen}, 200))
	call("GET", "/api/flows/"+otherFlow+"/pinned-files/"+pinned.ID, nil, 404)

	// Settings show the store's usage and refuse unknown stores.
	var settings struct {
		Binary      struct{ Store string }
		BinaryUsage struct{ Files, Bytes int64 }
	}
	json.Unmarshal(call("GET", "/api/flows/settings", nil, 200), &settings)
	if settings.Binary.Store != "local" || settings.BinaryUsage.Files == 0 || settings.BinaryUsage.Bytes < 1<<20 {
		t.Fatalf("settings %+v", settings)
	}
	call("PUT", "/api/flows/settings", map[string]any{"binary": map[string]any{"store": "ftp"}}, 400)
	call("PUT", "/api/flows/settings", map[string]any{"binary": map[string]any{"store": "s3", "repository": platform.ID()}}, 400)

	// Pruning the runs lets the sweep remove their files, past the grace
	// period only; pinned files stay while the Flow does.
	count := func() (n int) {
		db.QueryRow(ctx, `SELECT count(*) FROM flow_binary_files`).Scan(&n)
		return
	}
	before := count()
	if _, err = db.Exec(ctx, `DELETE FROM flow_runs`); err != nil {
		t.Fatal(err)
	}
	if n, _, err := app.Flows.SweepBinary(ctx, time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("sweep inside the grace period: %d %v", n, err)
	}
	n, blobs, err := app.Flows.SweepBinary(ctx, time.Now().Add(time.Minute))
	if err != nil || n == 0 || blobs == 0 || count() != before-int(n) {
		t.Fatalf("sweep: %d files %d blobs of %d, %v", n, blobs, before, err)
	}
	if _, body = do("GET", "/api/flows/"+flow+"/pinned-files/"+pinned.ID, "", nil, 200); string(body) != "web01\n" {
		t.Fatalf("pinned file after the sweep %q", body)
	}
	call("GET", "/api/flows/"+flow+"/pinned-files/"+at.ID, nil, 200)

	// The store moves to an S3 Backup Repository's bucket.
	endpoint, bucket := fakestore.S3(t)
	repo := id(call("POST", "/api/backup-repositories", map[string]any{"name": "objects", "kind": "s3", "password": "p",
		"config": map[string]any{"provider": "minio", "endpoint": endpoint, "bucket": "bucket", "region": "us-east-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "access", "AWS_SECRET_ACCESS_KEY": "s3-secret-key"}}, 200))
	s3 := map[string]any{"store": "s3", "repository": repo, "prefix": "flow-files"}
	var check struct {
		OK      bool
		Message string
	}
	json.Unmarshal(call("POST", "/api/flows/settings/binary/test", s3, 200), &check)
	if !check.OK {
		t.Fatalf("store test %+v", check)
	}
	json.Unmarshal(call("POST", "/api/flows/settings/binary/test", map[string]any{"store": "s3", "repository": platform.ID()}, 200), &check)
	if check.OK {
		t.Fatal("a missing repository passed the test")
	}
	call("PUT", "/api/flows/settings", map[string]any{"privateHosts": []string{"127.0.0.1"}, "binary": s3}, 200)
	json.Unmarshal(call("GET", "/api/flows/settings", nil, 200), &settings)
	if body := string(call("GET", "/api/flows/settings", nil, 200)); strings.Contains(body, "s3-secret-key") || !strings.Contains(body, `"objects"`) {
		t.Fatalf("settings %s", body)
	}
	r = run()
	keys := bucket.Keys()
	if len(keys) == 0 {
		t.Fatal("nothing in the bucket")
	}
	for _, k := range keys {
		if !strings.HasPrefix(k, "flow-files/") {
			t.Errorf("key %s outside the prefix", k)
		}
		if b, _ := bucket.Get(k); bytes.Contains(b, []byte("web01")) {
			t.Errorf("%s holds plain text", k)
		}
	}
	fetched = files(r.CurrentJob, "fetch")[0]["data"]
	if _, body = do("GET", "/api/flow-runs/"+r.CurrentJob+"/files/"+fetched.ID, "", nil, 200); string(body) != report {
		t.Fatalf("download from S3 %q", body)
	}
	// Files kept locally before the move still read from there.
	if _, body = do("GET", "/api/flows/"+flow+"/pinned-files/"+pinned.ID, "", nil, 200); string(body) != "web01\n" {
		t.Fatalf("local pinned file after the move %q", body)
	}

	// A webhook takes an upload and answers with a file made from it.
	upload2 := map[string]any{
		"nodes": []any{
			simple("hook", "Hook", "trigger.webhook", map[string]any{"method": "POST", "path": "/convert", "auth": "none", "respond": "respondNode"}),
			simple("rows", "Rows", "core.extractFromFile", map[string]any{"format": "csv", "binaryProperty": "report"}),
			simple("json", "JSON", "core.convertToFile", map[string]any{"format": "json", "fileName": "report.json"}),
			simple("reply", "Reply", "core.respond", map[string]any{"respondWith": "binary"}),
		},
		"edges": []any{edge("e1", "hook", "rows"), edge("e2", "rows", "json"), edge("e3", "json", "reply")},
	}
	call("POST", "/api/flows", map[string]any{"name": "convert", "kind": "graph", "graph": upload2}, 200)
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	mw.WriteField("note", "weekly")
	part, _ := mw.CreateFormFile("report", "report.csv")
	io.WriteString(part, report)
	mw.Close()
	req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/r/convert", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/json" || res.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "report.json") || compact(body) != `[{"cpu":"41.5","host":"web01"},{"cpu":"7","host":"db01"}]` {
		t.Fatalf("convert: %d %v %s", res.StatusCode, res.Header, body)
	}
	// Over the per-request upload limit is refused before a run starts.
	req, _ = http.NewRequestWithContext(ctx, "POST", srv.URL+"/r/convert", bytes.NewReader(bytes.Repeat([]byte("x"), 33<<20)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	if res, err = http.DefaultClient.Do(req); err != nil || res.StatusCode != 413 {
		t.Fatalf("large upload: %v %v", res, err)
	}
	res.Body.Close()
	// So is a request with more files than a run takes.
	post := func(p string, fill func(*multipart.Writer)) (int, string) {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fill(mw)
		mw.Close()
		req, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+p, &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-WMI-Request", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := post("/r/convert", func(mw *multipart.Writer) {
		for i := range 21 {
			part, _ := mw.CreateFormFile("report", "r"+string(rune('a'+i))+".csv")
			io.WriteString(part, report)
		}
	}); code != 413 || !strings.Contains(body, "at most 20 files") {
		t.Fatalf("21 files: %d %s", code, body)
	}

	// A Form sent as multipart without files keeps its fields' types.
	survey := map[string]any{
		"nodes": []any{simple("form", "Survey", "trigger.form", map[string]any{"path": "/survey", "title": "Survey",
			"form": map[string]any{"type": "object", "required": []any{"score"}, "properties": map[string]any{
				"score": map[string]any{"type": "integer"}, "ok": map[string]any{"type": "boolean"}, "note": map[string]any{"type": "string"}}}})},
		"edges": []any{},
	}
	surveyID := id(call("POST", "/api/flows", map[string]any{"name": "survey", "kind": "graph", "graph": survey}, 200))
	if code, body := post("/form/survey", func(mw *multipart.Writer) {
		mw.WriteField("score", "4")
		mw.WriteField("ok", "true")
		mw.WriteField("note", "12")
	}); code != 200 {
		t.Fatalf("survey: %d %s", code, body)
	}
	var runs []struct{ JobID, State string }
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		json.Unmarshal(call("GET", "/api/flows/"+surveyID+"/runs", nil, 200), &runs)
		if len(runs) > 0 && runs[0].State == "succeeded" {
			break
		}
	}
	var page struct {
		Items []struct{ JSON map[string]any }
	}
	json.Unmarshal(call("GET", "/api/flow-runs/"+runs[0].JobID+"/nodes/form", nil, 200), &page)
	if len(page.Items) != 1 || page.Items[0].JSON["score"] != 4.0 || page.Items[0].JSON["ok"] != true || page.Items[0].JSON["note"] != "12" {
		t.Fatalf("survey item %+v", page.Items)
	}
}
