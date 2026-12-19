package iac

import (
	"strings"
	"testing"
)

// TestParsePulumiPreview reads a preview's steps as resource changes: the
// stack, unchanged steps and the halves of a replacement are left out,
// values are masked; secret outputs keep no value.
func TestParsePulumiPreview(t *testing.T) {
	preview := `{"steps":[
{"op":"same","urn":"urn:pulumi:dev::p::pulumi:pulumi:Stack::p-dev","newState":{"type":"pulumi:pulumi:Stack"}},
{"op":"create","urn":"urn:pulumi:dev::p::aws:s3/bucket:Bucket::assets","provider":"urn:pulumi:dev::p::pulumi:providers:aws::default::1","newState":{"type":"aws:s3/bucket:Bucket","inputs":{"key":"[secret]","note":"uses hunter22"}}},
{"op":"create-replacement","urn":"urn:pulumi:dev::p::aws:sqs/queue:Queue::jobs"},
{"op":"replace","urn":"urn:pulumi:dev::p::aws:sqs/queue:Queue::jobs","oldState":{"type":"aws:sqs/queue:Queue","inputs":{"fifo":false}},"newState":{"type":"aws:sqs/queue:Queue","inputs":{"fifo":true}}},
{"op":"delete-replaced","urn":"urn:pulumi:dev::p::aws:sqs/queue:Queue::jobs"},
{"op":"delete","urn":"urn:pulumi:dev::p::aws:iam/role:Role::old","oldState":{"type":"aws:iam/role:Role","inputs":{}}},
{"op":"import","urn":"urn:pulumi:dev::p::aws:s3/bucket:Bucket::kept","newState":{"type":"aws:s3/bucket:Bucket","inputs":{}}}
]}`
	d, err := parsePulumiPreview(strings.NewReader(preview), []string{"hunter22"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary != (Summary{Add: 2, Destroy: 2, Import: 1}) || len(d.Changes) != 4 || len(d.all) != 4 {
		t.Fatalf("summary %+v changes %d", d.Summary, len(d.Changes))
	}
	c := d.Changes[0]
	if c.Name != "assets" || c.Provider != "pulumi:providers:aws" || c.Action != "create" {
		t.Fatalf("change %+v", c)
	}
	if after := c.After.(map[string]any); strings.Contains(after["note"].(string), "hunter22") || after["key"] != "[secret]" {
		t.Fatalf("not masked %+v", after)
	}
	if d.Changes[1].Action != "replace" || d.Changes[3].Importing != true {
		t.Fatalf("changes %+v", d.Changes)
	}
	if _, err := parsePulumiPreview(strings.NewReader("Previewing update"), nil); err == nil {
		t.Fatal("text read as a preview")
	}
	out := readPulumiOutputs([]byte(`{"url":"https://example.com","token":"[secret]","bad name":1}`))
	if len(out) != 2 {
		t.Fatalf("outputs %+v", out)
	}
	for _, o := range out {
		if o.Name == "token" && (!o.Sensitive || o.Value != nil) || o.Name == "url" && (o.Sensitive || string(o.Value) != `"https://example.com"`) {
			t.Fatalf("output %+v", o)
		}
	}
	p := Project{Tool: "pulumi"}
	for _, in := range []EnvironmentInput{{Backend: "builtin", WorkspaceName: "dev"}, {Backend: "repository"}, {Backend: "repository", WorkspaceName: "dev", CostEstimate: true}} {
		if checkPulumi(p, in) == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
	if checkPulumi(p, EnvironmentInput{Backend: "repository", WorkspaceName: "dev"}) != nil || !strings.Contains(runScript, "--plan /work/.wmi-in/plan.bin") {
		t.Fatal("a Pulumi environment refused, or an apply not from its plan")
	}
}
