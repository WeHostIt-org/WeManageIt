package iac

import (
	"fmt"
	"strings"
	"testing"
)

// TestParsePulumiPreview reads a preview's steps as resource changes: the
// stack, unchanged steps and the halves of a replacement are left out,
// values are masked; secret outputs keep no value.
func TestParsePulumiPlan(t *testing.T) {
	plan := `{"manifest":{},"resourcePlans":{
"urn:pulumi:dev::p::pulumi:pulumi:Stack::p-dev":{"steps":["same"]},
"urn:pulumi:dev::p::aws:s3/bucket:Bucket::assets":{"goal":{"type":"aws:s3/bucket:Bucket","name":"assets","provider":"urn:pulumi:dev::p::pulumi:providers:aws::default::1",
 "inputDiff":{"adds":{"bucket":"assets","key":{"4dabf18193072939515e22adb298388d":"1b47061264138c4ac30d75fd1eb44270","ciphertext":"abc"},"note":"uses hunter22"}}},"steps":["create"]},
"urn:pulumi:dev::p::aws:sqs/queue:Queue::jobs":{"goal":{"type":"aws:sqs/queue:Queue","name":"jobs","inputDiff":{"updates":{"fifo":true,"tags":{"arn":["04da6b54-80e4-46f7-96ec-b56ff0331ba9"]}},"deletes":["delay"]},"protect":true,"deleteBeforeReplace":false,"aliases":["urn:pulumi:dev::p::aws:sqs/queue:Queue::old-jobs"]},"steps":["create-replacement","replace","delete-replaced"]},
"urn:pulumi:dev::p::aws:iam/role:Role::old":{"steps":["delete"]},
"urn:pulumi:dev::p::aws:s3/bucket:Bucket::kept":{"goal":{"type":"aws:s3/bucket:Bucket","name":"kept"},"steps":["import"]},
"urn:pulumi:dev::p::pulumi:providers:aws::default":{"goal":{"type":"pulumi:providers:aws","name":"default","inputDiff":{"adds":{"accessKey":"AKIAEXAMPLE"}}},"steps":["create"]},
"urn:pulumi:dev::p::aws:iam/role:Role::app":{"goal":{"type":"aws:iam/role:Role"},"steps":["same"]}
}}`
	d, err := parsePulumiPlan([]byte(plan), []string{"hunter22"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Summary != (Summary{Add: 3, Destroy: 2, Import: 1, Deferred: 1}) || len(d.Changes) != 5 || len(d.all) != 5 {
		t.Fatalf("summary %+v changes %+v", d.Summary, d.Changes)
	}
	by := map[string]ResourceChange{}
	for _, c := range d.Changes {
		by[c.Name] = c
	}
	c := by["assets"]
	if c.Type != "aws:s3/bucket:Bucket" || c.Provider != "pulumi:providers:aws" || c.Action != "create" {
		t.Fatalf("change %+v", c)
	}
	if after := c.After.(map[string]any); strings.Contains(after["note"].(string), "hunter22") || after["key"] != "[secret]" {
		t.Fatalf("not masked %+v", after)
	}
	if by["jobs"].Action != "replace" || by["jobs"].Reason != "removes 1 inputs; values decided at apply" || by["old"].Action != "delete" || !by["kept"].Importing {
		t.Fatalf("changes %+v", d.Changes)
	}
	if p := by["default"]; p.After != SensitiveValue || strings.Contains(fmt.Sprint(d.all), "AKIAEXAMPLE") {
		t.Fatalf("provider inputs shown %+v", p)
	}
	jobs := by["jobs"]
	if !jobs.Unknown || len(jobs.Operations) != 3 || strings.Join(jobs.Options, ",") != "aliases: 1,protect" || !strings.Contains(fmt.Sprint(jobs.After), UnknownValue) || strings.Contains(fmt.Sprint(jobs.After), pulumiUnknown) {
		t.Fatalf("jobs %+v", jobs)
	}
	// Step sequences Core does not know refuse the plan.
	for _, steps := range []string{`["refresh"]`, `["create","delete"]`, `["replace"]`, `["discard"]`} {
		odd := `{"resourcePlans":{"urn:pulumi:dev::p::aws:s3/bucket:Bucket::x":{"steps":` + steps + `}}}`
		if _, err := parsePulumiPlan([]byte(odd), nil); err == nil {
			t.Fatalf("steps %s accepted", steps)
		}
	}
	if _, err := parsePulumiPlan([]byte("Previewing update"), nil); err == nil {
		t.Fatal("text read as a plan")
	}
	if !strings.Contains(runScript, "--save-plan /work/.wmi-out/plan.bin ||") || strings.Contains(runScript, "--json --save-plan") {
		t.Fatal("the preview's own JSON is still read")
	}
	for _, s := range []string{"dev", "acme/site/dev", "site/prod.eu"} {
		if !stackPattern.MatchString(s) {
			t.Fatalf("stack %s refused", s)
		}
	}
	for _, s := range []string{"../x", "a/../b", "a/b/c/d", "a//b", "/a"} {
		if stackPattern.MatchString(s) {
			t.Fatalf("stack %s accepted", s)
		}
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
