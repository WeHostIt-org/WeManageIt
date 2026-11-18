package flows

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
)

// fakeS3 is a path-style S3 bucket in memory that needs signed requests.
type fakeS3 struct {
	mu      sync.Mutex
	bucket  string
	objects map[string]fakeObject
}

type fakeObject struct {
	data  []byte
	ctype string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIDTEST/") {
		w.WriteHeader(403)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>unsigned</Message></Error>")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rest, ok := strings.CutPrefix(r.URL.Path, "/"+f.bucket)
	if !ok {
		w.WriteHeader(404)
		return
	}
	key := strings.TrimPrefix(rest, "/")
	if key == "" && r.Method == "GET" {
		f.list(w, r.URL.Query())
		return
	}
	switch r.Method {
	case "PUT":
		if src := r.Header.Get("X-Amz-Copy-Source"); src != "" {
			from, _ := url.PathUnescape(strings.TrimPrefix(src, "/"+f.bucket+"/"))
			o, ok := f.objects[from]
			if !ok {
				w.WriteHeader(404)
				io.WriteString(w, "<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>")
				return
			}
			f.objects[key] = o
			io.WriteString(w, "<CopyObjectResult><ETag>\"e\"</ETag></CopyObjectResult>")
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.objects[key] = fakeObject{data: b, ctype: r.Header.Get("Content-Type")}
		w.Header().Set("ETag", `"etag"`)
	case "GET", "HEAD":
		o, ok := f.objects[key]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, "<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>")
			return
		}
		w.Header().Set("Content-Type", o.ctype)
		w.Header().Set("ETag", `"etag"`)
		w.Header().Set("Content-Length", fmt.Sprint(len(o.data)))
		w.Header().Set("Last-Modified", time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC).Format(http.TimeFormat))
		if r.Method == "GET" {
			w.Write(o.data)
		}
	case "DELETE":
		delete(f.objects, key)
		w.WriteHeader(204)
	}
}

func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
	type content struct {
		Key          string
		Size         int
		LastModified string
		ETag         string
	}
	type prefix struct{ Prefix string }
	var out struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		Contents              []content
		CommonPrefixes        []prefix
		IsTruncated           bool
		NextContinuationToken string
	}
	keys := []string{}
	for k := range f.objects {
		if strings.HasPrefix(k, q.Get("prefix")) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	start := 0
	fmt.Sscan(q.Get("continuation-token"), &start)
	max := 1000
	fmt.Sscan(q.Get("max-keys"), &max)
	seen := map[string]bool{}
	for i := start; i < len(keys); i++ {
		if len(out.Contents)+len(out.CommonPrefixes) == max {
			out.IsTruncated, out.NextContinuationToken = true, fmt.Sprint(i)
			break
		}
		k := keys[i]
		if d := q.Get("delimiter"); d != "" {
			if j := strings.Index(k[len(q.Get("prefix")):], d); j >= 0 {
				p := k[:len(q.Get("prefix"))+j+len(d)]
				if !seen[p] {
					seen[p] = true
					out.CommonPrefixes = append(out.CommonPrefixes, prefix{p})
				}
				continue
			}
		}
		out.Contents = append(out.Contents, content{Key: k, Size: len(f.objects[k].data), LastModified: "2026-11-05T00:00:00.000Z", ETag: `"etag"`})
	}
	b, _ := xml.Marshal(out)
	w.Write(b)
}

func TestObjectStorageNode(t *testing.T) {
	fs := &fakeS3{bucket: "files", objects: map[string]fakeObject{}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	f := &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "bucket", Type: "s3", Values: map[string]any{
		"bucket": "files", "endpoint": srv.URL, "region": "eu-west-1", "accessKeyId": "AKIDTEST", "secretAccessKey": "s3-secret-key", "pathStyle": true}, AdminSaved: true}}}
	run := func(params map[string]any, in ...Item) []Item {
		t.Helper()
		out, _, err := runIntegration(t, f, "core.objectStorage", params, "", in...)
		if err != nil {
			t.Fatalf("%v: %v", params["operation"], err)
		}
		return out[0]
	}

	out := run(map[string]any{"operation": "putObject", "key": "{{ $json.key }}", "content": "{{ $json.body }}"},
		items(map[string]any{"key": "reports/a.txt", "body": "hello"}, map[string]any{"key": "reports/2026/b.txt", "body": "b"}, map[string]any{"key": "top.txt", "body": "t"})...)
	if len(out) != 3 || out[0].JSON["contentType"] != "text/plain; charset=utf-8" || string(fs.objects["reports/a.txt"].data) != "hello" {
		t.Fatalf("put: %s", jsonString(jsonOf(out)))
	}
	run(map[string]any{"operation": "putObject", "key": "bin/x.png", "content": "iVBORw==", "encoding": "base64", "contentType": "image/png"})
	if o := fs.objects["bin/x.png"]; string(o.data) != "\x89PNG" || o.ctype != "image/png" {
		t.Fatalf("base64 put: %q %s", o.data, o.ctype)
	}

	out = run(map[string]any{"operation": "listObjects", "prefix": "reports/", "delimiter": "/"})
	if jsonString(jsonOf(out)) != `[{"prefix":"reports/2026/"},{"etag":"etag","key":"reports/a.txt","lastModified":"2026-11-05T00:00:00Z","size":5}]` {
		t.Fatalf("list with a delimiter: %s", jsonString(jsonOf(out)))
	}
	// Paging: a limit stops early; Return all follows continuation tokens.
	if out = run(map[string]any{"operation": "listObjects", "limit": 2.0}); len(out) != 2 {
		t.Fatalf("limit: %d", len(out))
	}
	for i := range 1100 {
		fs.objects[fmt.Sprintf("many/%04d", i)] = fakeObject{data: []byte("x")}
	}
	if out = run(map[string]any{"operation": "listObjects", "prefix": "many/", "returnAll": true}); len(out) != 1100 {
		t.Fatalf("return all: %d", len(out))
	}

	out = run(map[string]any{"operation": "getObject", "key": "reports/a.txt"})
	if out[0].JSON["data"] != "hello" || out[0].JSON["encoding"] != "text" || out[0].JSON["size"] != 5 {
		t.Fatalf("get: %s", jsonString(jsonOf(out)))
	}
	if out = run(map[string]any{"operation": "getObject", "key": "bin/x.png", "format": "base64"}); out[0].JSON["data"] != "iVBORw==" {
		t.Fatalf("get base64: %s", jsonString(jsonOf(out)))
	}
	if _, _, err := runIntegration(t, f, "core.objectStorage", map[string]any{"operation": "getObject", "key": "bin/x.png"}, ""); err == nil || !strings.Contains(err.Error(), "base64") {
		t.Fatalf("binary as text: %v", err)
	}
	fs.objects["big"] = fakeObject{data: make([]byte, maxObjectRead+1)}
	if _, _, err := runIntegration(t, f, "core.objectStorage", map[string]any{"operation": "getObject", "key": "big", "format": "base64"}, ""); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("size cap: %v", err)
	}
	if _, _, err := runIntegration(t, f, "core.objectStorage", map[string]any{"operation": "getObject", "key": "missing"}, ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing object: %v", err)
	}

	run(map[string]any{"operation": "copyObject", "sourceKey": "reports/a.txt", "key": "copy/a.txt"})
	if string(fs.objects["copy/a.txt"].data) != "hello" {
		t.Fatal("copy did not copy")
	}
	out = run(map[string]any{"operation": "deleteObject", "key": "copy/a.txt"})
	if _, ok := fs.objects["copy/a.txt"]; ok || out[0].JSON["deleted"] != true {
		t.Fatalf("delete: %s", jsonString(jsonOf(out)))
	}

	out = run(map[string]any{"operation": "presignUrl", "key": "reports/a.txt", "method": "PUT", "expiry": 600.0})
	u, err := url.Parse(str(out[0].JSON["url"]))
	if err != nil || u.Path != "/files/reports/a.txt" || u.Query().Get("X-Amz-Expires") != "600" || u.Query().Get("X-Amz-Signature") == "" || strings.Contains(u.String(), "s3-secret-key") {
		t.Fatalf("presign: %s", jsonString(jsonOf(out)))
	}
	if len(f.done) == 0 || f.done[len(f.done)-1] != nil {
		t.Fatalf("audit entries: %v", f.done)
	}

	// A backup repository needs the run's user to be allowed to use one.
	n := Node{ID: "node", Name: "Node", Type: "core.objectStorage", Parameters: map[string]any{"source": "repository", "repository": "repo-1", "operation": "listObjects"}}
	g := &Graph{Nodes: []Node{n}}
	r := testGraphRun(t, g)
	opened := 0
	repoPrefix := "restic/office/"
	r.m.Backups = &BackupStorage{
		List: func(context.Context) ([]Choice, error) { return []Choice{{Value: "repo-1", Label: "Offsite"}}, nil },
		Open: func(_ context.Context, ref string) (BackupBucket, error) {
			opened++
			return BackupBucket{Client: &s3.Client{Endpoint: srv.URL, Region: "us-east-1", Bucket: "files", AccessKey: "AKIDTEST", SecretKey: "repo-secret", PathStyle: true},
				ID: "repo-1", Name: "Offsite", Prefix: repoPrefix}, nil
		},
	}
	in := []Item{{JSON: map[string]any{}}}
	r.record(&g.Nodes[0], [][]Item{in})
	call := func(role string, params map[string]any) error {
		r.actor = platform.User{ID: "u2", Username: "op", Role: role}
		g.Nodes[0].Parameters = map[string]any{"source": "repository", "repository": "repo-1", "key": "top.txt", "content": "x", "sourceKey": "top.txt"}
		for k, v := range params {
			g.Nodes[0].Parameters[k] = v
		}
		_, err := typeOf("core.objectStorage").Run(context.Background(), &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: [][]Item{in}, All: in, creds: &nodeCreds{}})
		return err
	}
	if err := call("operator", map[string]any{"operation": "listObjects"}); err == nil || !strings.Contains(err.Error(), "may not use backup repositories") || opened != 0 {
		t.Fatalf("an operator used a backup repository: %v", err)
	}
	if err := call("admin", map[string]any{"operation": "getObject"}); err != nil || opened != 1 {
		t.Fatalf("an administrator reading a backup repository: %v", err)
	}

	// Restic's prefix is read-only: no write, copy into it, delete or
	// presigned upload at or under it; look-alike keys beside it are fine.
	fs.objects["restic/office/config"] = fakeObject{data: []byte("cfg")}
	for _, c := range []struct {
		params  map[string]any
		allowed bool
	}{
		{map[string]any{"operation": "putObject", "key": "restic/office/data/ab"}, false},
		{map[string]any{"operation": "putObject", "key": "restic/office"}, false},
		{map[string]any{"operation": "putObject", "key": "/restic/office/keys/k"}, false},
		{map[string]any{"operation": "putObject", "key": "restic/office//x"}, false},
		{map[string]any{"operation": "copyObject", "sourceKey": "top.txt", "key": "restic/office/x"}, false},
		{map[string]any{"operation": "deleteObject", "key": "restic/office/config"}, false},
		{map[string]any{"operation": "presignUrl", "method": "PUT", "key": "restic/office/x"}, false},
		{map[string]any{"operation": "putObject", "key": "restic/officex/a"}, true},
		{map[string]any{"operation": "putObject", "key": "restic/office-old/a"}, true},
		{map[string]any{"operation": "putObject", "key": "restic/a"}, true},
		{map[string]any{"operation": "deleteObject", "key": "restic/officex/a"}, true},
		{map[string]any{"operation": "copyObject", "sourceKey": "restic/office/config", "key": "exports/config"}, true},
		{map[string]any{"operation": "presignUrl", "method": "PUT", "key": "uploads/x"}, true},
		{map[string]any{"operation": "presignUrl", "method": "GET", "key": "restic/office/config"}, true},
		{map[string]any{"operation": "getObject", "key": "restic/office/config"}, true},
		{map[string]any{"operation": "listObjects", "prefix": "restic/office/"}, true},
	} {
		err := call("admin", c.params)
		if c.allowed != (err == nil) || !c.allowed && !strings.Contains(err.Error(), "keeps its backups") {
			t.Fatalf("%v: allowed %v, got %v", c.params, c.allowed, err)
		}
	}
	if string(fs.objects["restic/office/config"].data) != "cfg" {
		t.Fatal("the repository's config was changed")
	}

	// With no prefix restic owns the whole bucket: reads only.
	repoPrefix = ""
	for _, c := range []struct {
		params  map[string]any
		allowed bool
	}{
		{map[string]any{"operation": "putObject", "key": "anything.txt"}, false},
		{map[string]any{"operation": "copyObject", "key": "copy.txt"}, false},
		{map[string]any{"operation": "deleteObject", "key": "top.txt"}, false},
		{map[string]any{"operation": "presignUrl", "method": "PUT", "key": "x"}, false},
		{map[string]any{"operation": "presignUrl", "method": "GET", "key": "top.txt"}, true},
		{map[string]any{"operation": "getObject", "key": "top.txt"}, true},
		{map[string]any{"operation": "listObjects"}, true},
	} {
		err := call("admin", c.params)
		if c.allowed != (err == nil) || !c.allowed && !strings.Contains(err.Error(), "whole bucket") {
			t.Fatalf("empty prefix %v: allowed %v, got %v", c.params, c.allowed, err)
		}
	}
	if _, ok := fs.objects["top.txt"]; !ok {
		t.Fatal("an object was deleted from a repository that owns its bucket")
	}

	opts, err := storageNode{}.options(context.Background(), r.m, platform.User{Role: "admin"}, NodeOptionsInput{Parameter: "repository"})
	if err != nil || len(opts.Options) != 1 || opts.Options[0].Label != "Offsite" {
		t.Fatalf("repository choices: %+v %v", opts, err)
	}
	if opts, _ = (storageNode{}).options(context.Background(), r.m, platform.User{Role: "viewer"}, NodeOptionsInput{Parameter: "repository"}); len(opts.Options) != 0 {
		t.Fatalf("a viewer was offered repositories: %+v", opts)
	}
}

// Audit 2026-11 M-4: Object Storage, Send Email and Database reach private
// and loopback addresses only with a resource an administrator saved.
func TestIntegrationNodesRefusePrivateForDeveloperResources(t *testing.T) {
	fs := &fakeS3{bucket: "files", objects: map[string]fakeObject{}}
	srv := httptest.NewServer(fs)
	defer srv.Close()
	s3res := &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "bucket", Type: "s3", Values: map[string]any{
		"bucket": "files", "endpoint": srv.URL, "region": "eu-west-1", "accessKeyId": "AKIDTEST", "secretAccessKey": "s3-secret-key", "pathStyle": true}}}}
	if _, _, err := runIntegration(t, s3res, "core.objectStorage", map[string]any{"operation": "listObjects"}, ""); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("object storage, developer resource on loopback: %v", err)
	}
	f := &fakeSMTP{}
	addr := f.serve(t, nil, false)
	mail := smtpResource(addr, nil)
	r := mail.res["res"]
	r.AdminSaved = false
	mail.res["res"] = r
	if _, _, err := runIntegration(t, mail, "core.sendEmail", map[string]any{"to": "a@example.com", "subject": "s", "text": "t"}, "", items(map[string]any{})...); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("send email, developer resource on loopback: %v", err)
	}
	// The connection string names the host, as connresources.DSN builds it:
	// with none, pgx falls back to its default, which on Linux is a socket
	// in /tmp and never reaches the guard.
	db := &fakeResources{dsn: "postgres://u:p@127.0.0.1:1/d?sslmode=disable", res: map[string]credentials.Resource{"res": {ID: "res", Name: "db", Type: "postgresql", Values: map[string]any{
		"host": "127.0.0.1", "port": "1", "user": "u", "password": "p", "dbname": "d"}}}}
	if _, _, err := runIntegration(t, db, "core.database", map[string]any{"operation": "executeQuery", "query": "SELECT 1"}, "", items(map[string]any{})...); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("database, developer resource on loopback: %v", err)
	}
}
