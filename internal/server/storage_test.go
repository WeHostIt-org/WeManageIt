package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/objectstore/fakestore"
)

// TestWorkspaceStorage covers a workspace's object storage on S3, Azure
// Blob and GCS stand-ins: who chooses it and who reads, writes and
// deletes files, keys kept inside the prefix, downloads served as
// attachments, a run reading a file reference and writing a new file, and
// the history of each object.
func TestWorkspaceStorage(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	s3URL, bucket := fakestore.S3(t)
	azureURL, container := fakestore.Azure(t)
	gcsURL, gcsKey, gcsBucket := fakestore.GCS(t)
	core := newInstance(t, ctx, raw, deno, "storage", 45)
	call := core.call
	jar, _ := cookiejar.New(nil)
	root := &http.Client{Jar: jar}
	call(root, "POST", "/api/auth/setup", map[string]string{"username": "root", "password": "root-password", "setupToken": "setup"}, 200)
	ws := idOf(call(root, "POST", "/api/workspaces", map[string]any{"name": "Files"}, 200))
	people := map[string]*http.Client{}
	for name, role := range map[string]string{"dana": "developer", "oscar": "operator", "vic": "viewer"} {
		call(root, "POST", "/api/users", map[string]string{"username": name, "password": name + "-password", "role": "viewer"}, 201)
		people[name] = core.login(t, name)
		call(root, "POST", "/api/workspaces/"+ws+"/invitations", map[string]string{"username": name, "role": role}, 200)
		var invites []struct{ ID string }
		json.Unmarshal(call(people[name], "GET", "/api/invitations", nil, 200), &invites)
		call(people[name], "POST", "/api/invitations/"+invites[0].ID+"/accept", nil, 200)
	}
	dana, oscar, vic := people["dana"], people["oscar"], people["vic"]
	base := "/api/workspaces/" + ws + "/storage"

	// Raw requests for file bodies.
	file := func(c *http.Client, method, key, body string, want int) ([]byte, http.Header) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, core.srv.URL+base+"/file?key="+key, strings.NewReader(body))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "text/plain")
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, key, res.StatusCode, data)
		}
		return data, res.Header
	}

	var cfg struct {
		Configured bool
		Resource   string
		Error      string
	}
	json.Unmarshal(call(vic, "GET", base, nil, 200), &cfg)
	if cfg.Configured {
		t.Fatal("storage configured from the start")
	}
	file(oscar, "PUT", "a.txt", "x", 409)
	s3Res := idOf(call(dana, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": "bucket", "type": "s3", "value": map[string]any{
		"bucket": "bucket", "endpoint": s3URL, "accessKeyId": "access", "secretAccessKey": "secret", "pathStyle": true}}, 200))
	call(dana, "PUT", base, map[string]any{"resourceId": s3Res}, 403)
	call(root, "PUT", base, map[string]any{"resourceId": s3Res, "prefix": "../up"}, 400)
	json.Unmarshal(call(root, "PUT", base, map[string]any{"resourceId": s3Res, "prefix": "wmi"}, 200), &cfg)
	if !cfg.Configured || cfg.Resource != "bucket" || cfg.Error != "" {
		t.Fatalf("configured %+v", cfg)
	}

	// Operators upload, viewers read, developers delete.
	file(vic, "PUT", "in/a.txt", "hello", 403)
	data, _ := file(oscar, "PUT", "in/a.txt", "hello", 200)
	var ref struct {
		S3   string
		Size int
	}
	json.Unmarshal(data, &ref)
	if ref.S3 != "in/a.txt" || ref.Size != 5 {
		t.Fatalf("reference %s", data)
	}
	if got, ok := bucket.Get("wmi/in/a.txt"); !ok || string(got) != "hello" {
		t.Fatalf("bucket %v", bucket.Keys())
	}
	file(oscar, "PUT", "../escape", "x", 400)
	file(oscar, "PUT", "in//b", "x", 400)
	data, header := file(vic, "GET", "in/a.txt", "", 200)
	if string(data) != "hello" || !strings.HasPrefix(header.Get("Content-Disposition"), "attachment") || header.Get("Content-Type") != "application/octet-stream" || header.Get("X-WMI-Content-Type") != "text/plain" {
		t.Fatalf("download %q %v", data, header)
	}
	file(vic, "GET", "in/none.txt", "", 404)

	// A run reads a file reference and writes a new file.
	script := "export async function main(input: { s3: string }) {\n" +
		"  const text = await wmi.storage.readText(input);\n" +
		"  return await wmi.storage.write(\"out/b.txt\", text.toUpperCase(), \"text/plain\");\n}\n"
	actionID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "upper", "script": script}, 200))
	var job struct{ ID string }
	json.Unmarshal(call(root, "POST", "/api/actions/"+actionID+"/run", map[string]any{"version": 1, "arguments": map[string]any{"input": map[string]any{"s3": "in/a.txt"}}}, 202), &job)
	for {
		var j struct{ State, Output string }
		json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
		if j.State == "pending" || j.State == "running" {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var result struct{ Result json.RawMessage }
		json.Unmarshal(call(root, "GET", "/api/actions/"+actionID+"/runs/"+job.ID+"/result", nil, 200), &result)
		if j.State != "succeeded" || !strings.Contains(string(result.Result), `"s3":"out/b.txt"`) {
			t.Fatalf("run %s %s %s", j.State, result.Result, j.Output+string(call(root, "GET", "/api/jobs/"+job.ID, nil, 200)))
		}
		break
	}
	if got, _ := bucket.Get("wmi/out/b.txt"); string(got) != "HELLO" {
		t.Fatalf("written %q", got)
	}
	var listing struct {
		Objects []struct {
			Key, WrittenBy string
			WrittenJob     *string
			Reads          int
			Size           int
		}
	}
	json.Unmarshal(call(vic, "GET", base+"/objects", nil, 200), &listing)
	if len(listing.Objects) != 2 || listing.Objects[0].Key != "in/a.txt" || listing.Objects[0].WrittenBy != "oscar" || listing.Objects[0].Reads != 2 ||
		listing.Objects[1].Key != "out/b.txt" || listing.Objects[1].WrittenJob == nil || *listing.Objects[1].WrittenJob != job.ID {
		t.Fatalf("listing %+v", listing.Objects)
	}
	json.Unmarshal(call(vic, "GET", base+"/objects?prefix=out/", nil, 200), &listing)
	if len(listing.Objects) != 1 {
		t.Fatalf("prefix listing %+v", listing.Objects)
	}
	file(oscar, "DELETE", "out/b.txt", "", 403)
	file(dana, "DELETE", "out/b.txt", "", 200)
	if _, ok := bucket.Get("wmi/out/b.txt"); ok {
		t.Fatal("not deleted")
	}

	// The same through Azure Blob Storage and Google Cloud Storage.
	stores := []struct {
		name  string
		value map[string]any
		check func() bool
	}{
		{"blob", map[string]any{"accountName": "account", "accountKey": "a2V5LWZvci10ZXN0cw==", "container": "container", "endpoint": azureURL},
			func() bool { b, ok := container.Get("c.txt"); return ok && string(b) == "cloud" }},
		{"gcs", map[string]any{"bucket": "bucket", "serviceAccountKey": gcsKey, "endpoint": gcsURL},
			func() bool { b, ok := gcsBucket.Get("c.txt"); return ok && string(b) == "cloud" }},
	}
	for _, s := range stores {
		kind := map[string]string{"blob": "azure_blob", "gcs": "gcs"}[s.name]
		id := idOf(call(root, "POST", "/api/connection-resources", map[string]any{"workspaceId": ws, "name": s.name, "type": kind, "value": s.value}, 200))
		call(root, "PUT", base, map[string]any{"resourceId": id}, 200)
		file(oscar, "PUT", "c.txt", "cloud", 200)
		if !s.check() {
			t.Fatalf("%s did not store the file", s.name)
		}
		if data, _ = file(vic, "GET", "c.txt", "", 200); !bytes.Equal(data, []byte("cloud")) {
			t.Fatalf("%s read %q", s.name, data)
		}
		json.Unmarshal(call(vic, "GET", base+"/objects", nil, 200), &listing)
		if len(listing.Objects) != 1 || listing.Objects[0].Key != "c.txt" {
			t.Fatalf("%s listing %+v", s.name, listing.Objects)
		}
	}
	// File inputs are references; a run without one is refused.
	fileInput := map[string]any{"type": "object", "properties": map[string]any{"report": map[string]any{"type": "object", "format": "file"}}, "required": []string{"report"}}
	call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "bad-file", "script": "export {}", "schema": map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string", "format": "file"}}}}, 400)
	reader := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "read-file", "schema": fileInput,
		"script": "const text = await wmi.storage.readText(args.report as { s3: string });\nawait Deno.writeTextFile(Deno.env.get(\"WMI_RESULT\")!, JSON.stringify(text.length));\n"}, 200))
	call(root, "POST", "/api/actions/"+reader+"/run", map[string]any{"version": 1, "arguments": map[string]any{"report": "c.txt"}}, 400)

	// Named volumes keep a folder between runs; a failed run saves nothing.
	counter := "export async function main(fail: boolean) {\n" +
		"  let n = 0;\n  try { n = Number(await Deno.readTextFile(\"state/count.txt\")); } catch { /* first run */ }\n" +
		"  await Deno.writeTextFile(\"state/count.txt\", String(n + 1));\n  if (fail) throw new Error(\"failing on purpose\");\n  return n + 1;\n}\n"
	call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "bad-volume", "script": counter,
		"settings": map[string]any{"volumes": []map[string]string{{"name": "../x", "path": "state"}}}}, 400)
	counterID := idOf(call(root, "POST", "/api/actions", map[string]any{"workspaceId": ws, "name": "count", "script": counter,
		"settings": map[string]any{"volumes": []map[string]string{{"name": "counter", "path": "state"}}}}, 200))
	runCounter := func(fail bool) (string, string) {
		var job struct{ ID string }
		json.Unmarshal(call(root, "POST", "/api/actions/"+counterID+"/run", map[string]any{"version": 1, "arguments": map[string]any{"fail": fail}}, 202), &job)
		for {
			var j struct{ State, Output string }
			json.Unmarshal(call(root, "GET", "/api/jobs/"+job.ID, nil, 200), &j)
			if j.State == "pending" || j.State == "running" {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			var result struct{ Result json.RawMessage }
			json.Unmarshal(call(root, "GET", "/api/actions/"+counterID+"/runs/"+job.ID+"/result", nil, 200), &result)
			return j.State + "\n" + j.Output, string(result.Result)
		}
	}
	for i, want := range []string{"1", "2"} {
		if output, result := runCounter(false); result != want || !strings.Contains(output, "Volume counter saved: 1 file(s) written") {
			t.Fatalf("run %d: %s %s", i, result, output)
		}
	}
	if output, _ := runCounter(true); !strings.HasPrefix(output, "failed") || !strings.Contains(output, "volumes were not saved") {
		t.Fatalf("failed run %s", output)
	}
	if output, result := runCounter(false); result != "3" || !strings.Contains(output, "Volume counter: 1 file(s) in state/") {
		t.Fatalf("after a failure %s %s", result, output)
	}
	if got, _ := gcsBucket.Get("volumes/counter/count.txt"); string(got) != "3" {
		t.Fatalf("volume in the bucket %q", got)
	}

	// A configured resource that its chooser can no longer use is reported.
	call(root, "DELETE", base, nil, 200)
	json.Unmarshal(call(vic, "GET", base, nil, 200), &cfg)
	if cfg.Configured {
		t.Fatal("still configured")
	}
}
