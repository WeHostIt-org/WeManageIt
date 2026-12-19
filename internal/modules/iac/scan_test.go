package iac

import (
	"errors"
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
