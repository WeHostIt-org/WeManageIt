package iac

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestParseScan reads each scanner's JSON, and a scan's result warns,
// fails from the environment's severity, or errors when it could not run;
// messages are masked.
func TestParseScan(t *testing.T) {
	tf, err := parseScan("tflint", []byte(`{"issues":[{"rule":{"name":"r1","severity":"error"},"message":"uses s3cr3t","range":{"filename":"a.tf","start":{"line":2}}}],"errors":[]}`))
	if err != nil || len(tf) != 1 || tf[0].Severity != "high" || tf[0].Line != 2 {
		t.Fatalf("tflint %+v %v", tf, err)
	}
	ck, err := parseScan("checkov", []byte(`[{"results":{"failed_checks":[{"check_id":"CKV_1","check_name":"n","file_path":"/a.tf","file_line_range":[4,5],"severity":null}]}},{"results":{"failed_checks":[]}}]`))
	if err != nil || len(ck) != 1 || ck[0].Severity != "medium" {
		t.Fatalf("checkov %+v %v", ck, err)
	}
	tv, err := parseScan("trivy", []byte(`{"Results":[{"Target":"a.tf","Misconfigurations":[{"ID":"X","Title":"t","Severity":"LOW","Status":"PASS"},{"ID":"Y","Title":"t","Severity":"CRITICAL","Status":"FAIL"}]}]}`))
	if err != nil || len(tv) != 1 || tv[0].Rule != "Y" {
		t.Fatalf("trivy %+v %v", tv, err)
	}
	if _, err := parseScan("trivy", []byte("not json")); err == nil {
		t.Fatal("bad JSON read")
	}
	if _, err := parseScan("checkov", nil); err == nil {
		t.Fatal("no findings file read")
	}
	r := scanResult("tflint", tf, nil, "", []string{"s3cr3t"})
	if r.Outcome != "warn" || r.Enforced || strings.Contains(r.Messages[0], "s3cr3t") {
		t.Fatalf("advisory %+v", r)
	}
	if r = scanResult("tflint", tf, nil, "high", nil); r.Outcome != "fail" || !r.Enforced {
		t.Fatalf("failing %+v", r)
	}
	if r = scanResult("tflint", tf, nil, "critical", nil); r.Outcome != "warn" {
		t.Fatalf("below the severity %+v", r)
	}
	if r = scanResult("trivy", nil, nil, "low", nil); r.Outcome != "pass" {
		t.Fatalf("clean %+v", r)
	}
	if r = scanResult("trivy", nil, errors.New("boom"), "low", nil); r.Outcome != "error" || !r.Enforced {
		t.Fatalf("broken %+v", r)
	}
	many := make([]finding, maxScanMessages+5)
	for i := range many {
		many[i] = finding{Severity: "low", Rule: "r"}
	}
	if r = scanResult("tflint", many, nil, "", nil); len(r.Messages) != maxScanMessages+1 {
		t.Fatalf("bounded %d", len(r.Messages))
	}
	if scanConfig("tflint")[0].Name != "wmi/tflint.hcl" || !strings.Contains(runScript, "--config=/wmi/tflint.hcl") || !strings.Contains(runScript, "--ignorefile /wmi/trivyignore") {
		t.Fatal("scanners do not use Core's configuration")
	}
}

// TestScanCopy leaves the scanners' own settings out of the scan copy and
// defuses inline suppressions; suppressed findings, parse errors and
// scanner errors are not hidden.
func TestScanCopy(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	put := func(name, body string) {
		tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(body)), Mode: 0o644})
		tw.Write([]byte(body))
	}
	put("work/net/main.tf", "resource \"x\" \"y\" { # tflint-ignore: all\n  #checkov:skip=CKV_1\n  # trivy:ignore:AVD-1\n}\n")
	for _, n := range []string{"work/net/.checkov.yml", "work/.tflint.hcl", "work/net/.tflint.d/plugins/p", "work/trivy.yaml", "work/.trivyignore.yaml"} {
		put(n, "x")
	}
	put("work/net/notes.txt", "# tflint-ignore: all")
	tw.WriteHeader(&tar.Header{Name: "work/net/extra.tf", Typeflag: tar.TypeSymlink, Linkname: "notes.txt"})
	tw.WriteHeader(&tar.Header{Name: "work/net/hard.tf", Typeflag: tar.TypeLink, Linkname: "work/net/notes.txt"})
	tw.WriteHeader(&tar.Header{Name: "work/net/huge.tf", Typeflag: tar.TypeReg, Size: maxConfigFile + 1})
	tw.Write(make([]byte, maxConfigFile+1))
	tw.Close()
	dir := t.TempDir()
	src := filepath.Join(dir, "src.tar")
	os.WriteFile(src, buf.Bytes(), 0o600)
	copyName, err := scanSource(src)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(copyName)
	f, _ := os.Open(copyName)
	defer f.Close()
	tr := tar.NewReader(f)
	seen := map[string]string{}
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(tr)
		seen[h.Name] = string(b)
	}
	if len(seen) != 2 || suppressionPattern.MatchString(seen["work/net/main.tf"]) || suppressionPattern.MatchString(seen["work/net/notes.txt"]) || seen["work/net/notes.txt"] == "" {
		t.Fatalf("scan copy %v", seen)
	}
	ck, err := parseScan("checkov", []byte(`{"results":{"failed_checks":[],"skipped_checks":[{"check_id":"CKV_2","check_name":"n","file_path":"/a.tf","severity":"HIGH"}]},"summary":{"parsing_errors":0}}`))
	if err != nil || len(ck) != 1 || !strings.HasPrefix(ck[0].Message, suppressedPrefix) {
		t.Fatalf("skipped checks %+v %v", ck, err)
	}
	if _, err := parseScan("checkov", []byte(`{"results":{"failed_checks":[]},"summary":{"parsing_errors":2}}`)); err == nil {
		t.Fatal("parse errors passed")
	}
	if _, err := parseScan("tflint", []byte(`{"issues":[{"rule":{"name":"r","severity":"warning"},"message":"m","range":{"filename":"a.tf","start":{"line":1}}}],"errors":[{"message":"bad module"}]}`)); err == nil {
		t.Fatal("tflint errors passed")
	}
	tv, err := parseScan("trivy", []byte(`{"Results":[{"Target":"a.tf","ModifiedFindings":[{"Status":"ignored","Finding":{"ID":"AVD-2","Title":"t","Severity":"CRITICAL"}}]}]}`))
	if err != nil || len(tv) != 1 || tv[0].Severity != "critical" {
		t.Fatalf("trivy suppressed %+v %v", tv, err)
	}
	if !strings.Contains(string(scanConfig("tflint")[0].Body), "plugin_dir") || !strings.Contains(runScript, `--chdir="$dir"`) {
		t.Fatal("tflint may load plugins from the repository")
	}
}
