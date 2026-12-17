package iac

import (
	"archive/tar"
	"bytes"
	"io"
	"strings"
	"testing"
)

type entry struct {
	name, body, link string
	kind             byte
	size             int64
}

func archive(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "abc"}})
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: 0o644, Linkname: e.link}
		switch e.kind {
		case tar.TypeReg:
			h.Size = int64(len(e.body))
			if e.size > 0 {
				h.Size = e.size
			}
		case tar.TypeDir:
			h.Mode = 0o755
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.kind == tar.TypeReg {
			body := e.body
			if e.size > 0 {
				body = strings.Repeat("x", int(e.size))
			}
			_, _ = tw.Write([]byte(body))
		}
	}
	_ = tw.Close()
	return &buf
}

var lim = limits{MaxBytes: 1 << 20, MaxFile: 64 << 10, MaxFiles: 50}

func file(name, body string) entry { return entry{name: name, body: body, kind: tar.TypeReg} }
func link(name, to string) entry   { return entry{name: name, link: to, kind: tar.TypeSymlink} }

// TestPrepareSource: a good repository is copied under work/, owned by
// the run's user, without Git data or CLI configuration.
func TestPrepareSource(t *testing.T) {
	src := archive(t,
		entry{name: "infra/", kind: tar.TypeDir},
		file("infra/main.tf", `module "net" { source = "../modules/net" }`+"\n"+"terraform {\n  required_providers {\n    aws = { source = \"hashicorp/aws\" }\n  }\n}\n"),
		file("infra/.terraform.lock.hcl", "# lock"),
		file("infra/.terraformrc", `provider_installation { filesystem_mirror { path = "/" } }`),
		file("infra/.terraform/providers/evil", "binary"),
		file("modules/net/main.tf", `module "x" { source = "git::https://gitlab.example.com/net.git?ref=v1" }`),
		link("infra/shared.tf", "../modules/net/main.tf"),
	)
	var out bytes.Buffer
	c, err := prepareSource(src, &out, "infra", lim)
	if err != nil {
		t.Fatal(err)
	}
	if !c.LockFile || c.ModuleSrc != 3 || len(c.Dropped) != 2 {
		t.Fatalf("check %+v", c)
	}
	tr := tar.NewReader(&out)
	names := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(h.Name, "work/") || h.Uid != RunUID || h.Gid != RunUID || h.Mode&0o7000 != 0 {
			t.Errorf("entry %q uid %d mode %o", h.Name, h.Uid, h.Mode)
		}
		names[h.Name] = true
	}
	for _, want := range []string{"work/", "work/infra/main.tf", "work/infra/.terraform.lock.hcl", "work/modules/net/main.tf", "work/infra/shared.tf"} {
		if !names[want] {
			t.Errorf("%s missing from %v", want, names)
		}
	}
	for _, gone := range []string{"work/infra/.terraformrc", "work/infra/.terraform/providers/evil"} {
		if names[gone] {
			t.Errorf("%s was copied", gone)
		}
	}
}

// TestHostileRepositories: links out of the folder, hard links, devices,
// huge files, too many files, traversal, a missing lock file and module
// sources that read local files or call inside addresses never reach a
// runner.
func TestHostileRepositories(t *testing.T) {
	lock := file(".terraform.lock.hcl", "# lock")
	many := []entry{lock}
	for i := 0; i < 60; i++ {
		many = append(many, file(strings.Repeat("a", i+1)+".txt", "x"))
	}
	cases := map[string][]entry{
		"link out":           {lock, link("secrets", "../../etc/passwd")},
		"absolute link":      {lock, link("secrets", "/etc/shadow")},
		"link to git":        {lock, link("x", ".git/config")},
		"hard link":          {lock, {name: "h", link: "main.tf", kind: tar.TypeLink}},
		"device":             {lock, {name: "dev", kind: tar.TypeChar}},
		"huge file":          {lock, {name: "big.bin", kind: tar.TypeReg, size: 70 << 10}},
		"traversal":          {lock, file("../escape.tf", "")},
		"absolute path":      {lock, file("/etc/x.tf", "")},
		"no lock file":       {file("main.tf", "")},
		"many files":         many,
		"local escape":       {lock, file("main.tf", `module "m" { source = "../../outside" }`)},
		"absolute module":    {lock, file("main.tf", `module "m" { source = "/etc" }`)},
		"home module":        {lock, file("main.tf", `module "m" { source = "~/.ssh" }`)},
		"file getter":        {lock, file("main.tf", `module "m" { source = "file::/etc/passwd" }`)},
		"file url":           {lock, file("main.tf", `module "m" { source = "git::file:///srv/repo.git" }`)},
		"metadata":           {lock, file("main.tf", `module "m" { source = "http://169.254.169.254/latest/meta-data" }`)},
		"metadata name":      {lock, file("main.tf", `module "m" { source = "git::https://metadata.google.internal/x.git" }`)},
		"private address":    {lock, file("main.tf", `module "m" { source = "git::https://10.0.0.5/x.git" }`)},
		"loopback":           {lock, file("main.tf", `module "m" { source = "https://127.0.0.1:8080/m.zip" }`)},
		"localhost":          {lock, file("main.tf", `module "m" { source = "git::ssh://git@localhost/x.git" }`)},
		"ssh private":        {lock, file("main.tf", `module "m" { source = "git@192.168.1.4:team/x.git" }`)},
		"json local":         {lock, file("main.tf.json", `{"module":{"m":{"source":"../../../x"}}}`)},
		"ipv6 metadata":      {lock, file("main.tf", `module "m" { source = "https://[fd00:ec2::254]/x" }`)},
		"core address":       {lock, file("main.tf", `module "m" { source = "https://core.wmi.internal:8080/x" }`)},
		"registry localhost": {lock, file("main.tf", `module "m" { source = "localhost:5000/ns/name/aws" }`)},
	}
	for name, entries := range cases {
		var out bytes.Buffer
		if _, err := prepareSource(archive(t, entries...), &out, ".", lim); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The project folder must be in the commit.
	if _, err := prepareSource(archive(t, lock), io.Discard, "infra", lim); err == nil {
		t.Error("a missing project folder was accepted")
	}
}

// TestModuleSources accepts ordinary sources.
func TestModuleSources(t *testing.T) {
	for _, src := range []string{"./modules/net", "hashicorp/aws", "terraform-aws-modules/vpc/aws", "registry.example.com/ns/name/aws",
		"git::https://gitlab.example.com/team/net.git?ref=v1.2", "github.com/example/module", "git@gitlab.example.com:team/net.git",
		"https://example.com/module.zip", "s3::https://s3.amazonaws.com/bucket/module.zip"} {
		if err := checkModuleSource("infra/main.tf", src, nil); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

// TestEnvFile: values cannot run commands or add flags, whatever they hold.
func TestEnvFile(t *testing.T) {
	got := envFile(map[string]string{"TF_VAR_a": "x'; rm -rf / #", "B": "$(id) `id` -flag\nnext"})
	want := "B='$(id) `id` -flag\nnext'\nTF_VAR_a='x'\\''; rm -rf / #'\n"
	if got != want {
		t.Fatalf("envFile = %q", got)
	}
	if strings.Contains(runScript, "{{") || strings.Contains(runScript, "%s") {
		t.Fatal("the run script takes values from text")
	}
}

// TestNames refuses variable names that would change how a run behaves.
func TestNames(t *testing.T) {
	for _, bad := range []string{"TF_CLI_ARGS", "TF_CLI_ARGS_plan", "tf_log", "LD_PRELOAD", "PATH", "HOME", "HTTPS_PROXY", "https_proxy", "GIT_SSH_COMMAND", "WMI_PATH", "1abc", "a-b", "a b", "BASH_ENV"} {
		if checkEnvName(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, good := range []string{"AWS_ACCESS_KEY_ID", "ARM_CLIENT_ID", "GOOGLE_CREDENTIALS", "region"} {
		if err := checkEnvName(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	pairs, err := ParseCredentialVariables("# keys\nAWS_ACCESS_KEY_ID=AKIAEXAMPLE\r\nAWS_SECRET_ACCESS_KEY=a=b=c\n\n")
	if err != nil || pairs["AWS_SECRET_ACCESS_KEY"] != "a=b=c" || len(pairs) != 2 {
		t.Fatalf("pairs %v %v", pairs, err)
	}
	for _, bad := range []string{"TF_CLI_ARGS=-target=x", "noequals", "LD_PRELOAD=/tmp/x.so"} {
		if _, err := ParseCredentialVariables(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// TestInputs checks images are pinned, networks are not the host's and
// proxies carry no password.
func TestInputs(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for _, good := range []string{"ghcr.io/opentofu/opentofu:1.9.0" + digest, "registry.example.com:5000/tools/tofu" + digest, "hashicorp/terraform:1.5.7" + digest} {
		in := RunnerImageInput{Name: "x", Tool: "tofu", Image: good}
		if err := in.check(); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"ghcr.io/opentofu/opentofu:1.9.0", "ghcr.io/opentofu/opentofu:latest", "x" + digest + " --privileged", "../x" + digest, "-v" + digest} {
		in := RunnerImageInput{Name: "x", Tool: "tofu", Image: bad}
		if in.check() == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if (&RunnerImageInput{Name: "x", Tool: "pulumi", Image: "a" + digest}).check() == nil {
		t.Error("tool pulumi accepted")
	}
	env := func(e EnvironmentInput) error {
		e.Name, e.RunnerKind, e.RunnerID = "prod", "server", "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e"
		return e.check()
	}
	for _, bad := range []EnvironmentInput{{Network: "host"}, {Network: "container:abc"}, {Network: "none", ProxyURL: "http://proxy:3128"},
		{Network: "egress", ProxyURL: "http://user:pass@proxy:3128"}, {Network: "egress", ProxyURL: "socks5://proxy:1080"}, {CPUs: 64}, {MemoryMB: 10}, {TimeoutMinutes: 1000}, {Pids: 1}} {
		if env(bad) == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	e := EnvironmentInput{}
	if err := env(e); err != nil {
		t.Fatal(err)
	}
	if blockedHost("gitlab.example.com") || !blockedHost("169.254.169.254") || !blockedHost("[::1]") || !blockedHost("100.100.100.200") {
		t.Error("blockedHost")
	}
}
