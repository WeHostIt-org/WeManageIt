package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAcceptance drives the Terraform CLI with this provider against a live
// WeManageIt server. Set TF_ACC=1, WMI_URL, WMI_API_KEY (an administrator's
// key on a disposable workspace) and TERRAFORM (the terraform binary).
func TestAcceptance(t *testing.T) {
	if os.Getenv("TF_ACC") == "" || os.Getenv("WMI_URL") == "" || os.Getenv("WMI_API_KEY") == "" {
		t.Skip("TF_ACC, WMI_URL and WMI_API_KEY required")
	}
	terraform := os.Getenv("TERRAFORM")
	if terraform == "" {
		terraform = "terraform"
	}
	dir := t.TempDir()
	plugins := filepath.Join(dir, "plugins")
	binary := filepath.Join(plugins, "terraform-provider-wemanageit")
	if os.PathSeparator == '\\' {
		binary += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	config := filepath.Join(dir, "terraformrc")
	os.WriteFile(config, []byte(fmt.Sprintf("provider_installation {\n  dev_overrides {\n    \"registry.terraform.io/wemanageit/wemanageit\" = %q\n  }\n  direct {}\n}\n", filepath.ToSlash(plugins))), 0600)
	work := filepath.Join(dir, "work")
	os.Mkdir(work, 0700)
	tf := func(want int, args ...string) string {
		t.Helper()
		cmd := exec.Command(terraform, args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "TF_CLI_CONFIG_FILE="+config, "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		code := 0
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != want {
			t.Fatalf("terraform %v exited %d, want %d:\n%s", args, code, want, out.String())
		}
		return out.String()
	}
	api := func(path string, out any) {
		t.Helper()
		req, _ := http.NewRequest("GET", strings.TrimRight(os.Getenv("WMI_URL"), "/")+path, nil)
		req.Header.Set("Authorization", "Bearer "+os.Getenv("WMI_API_KEY"))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s: %s", path, b)
		}
	}
	write := func(definition string, tags string) {
		os.WriteFile(filepath.Join(work, "main.tf"), []byte(`terraform {
  required_providers {
    wemanageit = { source = "wemanageit/wemanageit" }
  }
}
provider "wemanageit" {}

resource "wemanageit_environment" "local" {
  name     = "tf-local"
  endpoint = "unix:///var/run/docker.sock"
  tags     = [`+tags+`]
}

resource "wemanageit_stack" "web" {
  environment_id = wemanageit_environment.local.id
  name           = "tf-web"
  definition     = <<-EOT
`+definition+`  EOT
}

data "wemanageit_environments" "all" {
  depends_on = [wemanageit_environment.local]
}

output "environment_names" {
  value = [for e in data.wemanageit_environments.all.environments : e.name]
}
`), 0600)
	}
	type env struct {
		ID, Name string
		Tags     []string
	}
	type stack struct {
		ID, Name, Definition string
		Version              int
	}
	find := func() (env, stack) {
		var envs []env
		var stacks []stack
		api("/api/environments", &envs)
		api("/api/stacks", &stacks)
		var e env
		var s stack
		for _, x := range envs {
			if x.Name == "tf-local" {
				e = x
			}
		}
		for _, x := range stacks {
			if x.Name == "tf-web" {
				s = x
			}
		}
		return e, s
	}

	// Create.
	write("    services:\n      web:\n        image: nginx:alpine\n", `"terraform"`)
	out := tf(0, "apply", "-auto-approve", "-no-color")
	if !strings.Contains(out, "tf-local") {
		t.Fatalf("output lacks the environment:\n%s", out)
	}
	e, s := find()
	if e.ID == "" || strings.Join(e.Tags, ",") != "terraform" || s.Version != 1 || !strings.Contains(s.Definition, "nginx:alpine") {
		t.Fatalf("created %+v %+v", e, s)
	}
	// No drift after apply.
	tf(0, "plan", "-detailed-exitcode", "-no-color")

	// Update in place.
	write("    services:\n      web:\n        image: nginx:1.27\n", `"terraform", "web"`)
	tf(0, "apply", "-auto-approve", "-no-color")
	e2, s2 := find()
	if e2.ID != e.ID || s2.ID != s.ID || s2.Version != 2 || !strings.Contains(s2.Definition, "nginx:1.27") || strings.Join(e2.Tags, ",") != "terraform,web" {
		t.Fatalf("updated %+v %+v", e2, s2)
	}

	// A stack deleted outside Terraform is recreated.
	req, _ := http.NewRequest("DELETE", strings.TrimRight(os.Getenv("WMI_URL"), "/")+"/api/stacks/"+s.ID, nil)
	req.Header.Set("Authorization", "Bearer "+os.Getenv("WMI_API_KEY"))
	req.Header.Set("X-WMI-Request", "1")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("delete outside Terraform: %v", err)
	}
	if plan := tf(2, "plan", "-detailed-exitcode", "-no-color"); !strings.Contains(plan, "will be created") {
		t.Fatalf("plan after drift:\n%s", plan)
	}
	tf(0, "apply", "-auto-approve", "-no-color")
	if _, s3 := find(); s3.ID == "" || s3.ID == s.ID {
		t.Fatalf("recreated %+v", s3)
	}

	// Import an existing stack.
	_, s4 := find()
	tf(0, "state", "rm", "wemanageit_stack.web")
	tf(0, "import", "-no-color", "wemanageit_stack.web", s4.ID)
	tf(0, "plan", "-detailed-exitcode", "-no-color")

	// Destroy.
	tf(0, "destroy", "-auto-approve", "-no-color")
	if e5, s5 := find(); e5.ID != "" || s5.ID != "" {
		t.Fatalf("left behind %+v %+v", e5, s5)
	}
}
