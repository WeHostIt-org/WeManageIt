// Package deploy_test checks the files people install WeManageIt with:
// the Unraid templates, the Helm chart and the release job. The shell
// scripts have tests of their own beside them (test.sh).
package deploy_test

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"text/template"

	"gopkg.in/yaml.v3"
)

func read(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

type unraid struct {
	Name, Repository, Network, Privileged, ExtraParams, PostArgs string
	Config                                                       []struct {
		Name        string `xml:",attr"`
		Target      string `xml:",attr"`
		Default     string `xml:",attr"`
		Type        string `xml:",attr"`
		Description string `xml:",attr"`
		Required    string `xml:",attr"`
		Mask        string `xml:",attr"`
		Value       string `xml:",chardata"`
	}
}

func TestUnraidTemplates(t *testing.T) {
	files, _ := filepath.Glob("unraid/*.xml")
	if len(files) != 4 {
		t.Fatalf("templates %v", files)
	}
	compose := read(t, "../compose.yaml")
	for _, f := range files {
		var c unraid
		if err := xml.Unmarshal([]byte(read(t, f)), &c); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if c.Name+".xml" != filepath.Base(f) || c.Privileged != "false" || !strings.Contains(c.ExtraParams, "no-new-privileges:true") {
			t.Errorf("%s: name %q, privileged %q, params %q", f, c.Name, c.Privileged, c.ExtraParams)
		}
		// Other makers' images are the ones Compose runs, by digest.
		if !strings.HasPrefix(c.Repository, "registry.example.com/") {
			if !strings.Contains(compose, "image: "+c.Repository+"\n") {
				t.Errorf("%s runs %s, compose.yaml another", f, c.Repository)
			}
			if !strings.Contains(c.Repository, "@sha256:") {
				t.Errorf("%s: %s has no digest", f, c.Repository)
			}
		} else if !strings.HasPrefix(c.Repository, "registry.example.com/wemanageit/") || !strings.HasSuffix(c.Repository, ":VERSION@sha256:DIGEST") {
			t.Errorf("%s: %s does not ask for a version and digest", f, c.Repository)
		}
		for _, v := range c.Config {
			// Unraid shows a container's variables: passwords are in files.
			if (strings.Contains(v.Target, "PASSWORD") && !strings.HasSuffix(v.Target, "_FILE")) || v.Target == "DATABASE_URL" {
				t.Errorf("%s: %s is a password in the environment", f, v.Name)
			}
			if v.Type == "Port" && (v.Required != "true" || v.Default != "" || v.Value != "") {
				t.Errorf("%s: the port %s is not asked for", f, v.Name)
			}
			// Only the agent, whose work it is, asks for the Docker engine.
			if strings.Contains(v.Target, "docker.sock") && (c.Name != "wemanageit-agent" || !strings.HasPrefix(v.Description, "WARNING")) {
				t.Errorf("%s gives away the Docker socket", f)
			}
		}
	}
}

// chart renders the Helm chart without helm: the few functions its
// templates use, over the default values with some replaced.
func chart(t *testing.T, set map[string]any) map[string]string {
	t.Helper()
	out, err := render(t, set)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func render(t *testing.T, set map[string]any) (map[string]string, error) {
	t.Helper()
	var values map[string]any
	if err := yaml.Unmarshal([]byte(read(t, "helm/wemanageit/values.yaml")), &values); err != nil {
		t.Fatal(err)
	}
	for path, v := range set {
		at, parts := values, strings.Split(path, ".")
		for _, p := range parts[:len(parts)-1] {
			at = at[p].(map[string]any)
		}
		if _, ok := at[parts[len(parts)-1]]; !ok {
			t.Fatalf("values.yaml has no %s", path)
		}
		at[parts[len(parts)-1]] = v
	}
	root := template.New("")
	toYAML := func(v any) string { b, _ := yaml.Marshal(v); return strings.TrimSuffix(string(b), "\n") }
	indent := func(n int, s string) string {
		return strings.Repeat(" ", n) + strings.ReplaceAll(s, "\n", "\n"+strings.Repeat(" ", n))
	}
	empty := func(v any) bool {
		truth, _ := template.IsTrue(v)
		return !truth
	}
	root.Funcs(template.FuncMap{
		"include": func(name string, data any) (string, error) {
			var b bytes.Buffer
			err := root.ExecuteTemplate(&b, name, data)
			return b.String(), err
		},
		"nindent": func(n int, s string) string { return "\n" + indent(n, s) },
		"toYaml":  toYAML,
		"quote":   func(v any) string { return fmt.Sprintf("%q", fmt.Sprint(v)) },
		"ternary": func(a, b any, c bool) any {
			if c {
				return a
			}
			return b
		},
		"default": func(d, v any) any {
			if empty(v) {
				return d
			}
			return v
		},
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"merge": func(dst map[string]any, from ...map[string]any) map[string]any {
			for _, m := range from {
				for k, v := range m {
					if _, ok := dst[k]; !ok {
						dst[k] = v
					}
				}
			}
			return dst
		},
		"fail":         func(s string) (string, error) { return "", fmt.Errorf("%s", s) },
		"contains":     func(part, s string) bool { return strings.Contains(s, part) },
		"lookup":       func(...string) map[string]any { return map[string]any{} },
		"randAlphaNum": func(n int) string { return strings.Repeat("r", n) },
		"b64enc":       func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) },
	})
	files, _ := filepath.Glob("helm/wemanageit/templates/*")
	for _, f := range files {
		if _, err := root.New(filepath.Base(f)).Parse(read(t, f)); err != nil {
			t.Fatal(err)
		}
	}
	type object = map[string]any
	data := object{"Values": values, "Release": object{"Name": "test", "Namespace": "default"}, "Chart": object{"AppVersion": "1"}}
	out := map[string]string{}
	for _, f := range files {
		name := filepath.Base(f)
		if strings.HasPrefix(name, "_") {
			continue
		}
		var b bytes.Buffer
		if err := root.ExecuteTemplate(&b, name, data); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		out[name] = b.String()
	}
	return out, nil
}

func TestHelmChart(t *testing.T) {
	pinned := "@sha256:" + strings.Repeat("a", 64)
	database := map[string]any{"core.databaseSecret": "wemanageit-database", "image.server": "registry.example.com/wemanageit/server:1.4.2" + pinned, "image.agent": "registry.example.com/wemanageit/agent:1.4.2" + pinned}
	// No image is assumed, and a tag alone is refused unless allowed.
	for want, server := range map[string]any{"Set image.server": "", "has no @sha256: digest": "registry.example.com/wemanageit/server:1"} {
		if _, err := render(t, map[string]any{"core.databaseSecret": "x", "image.server": server}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("image.server %q: %v", server, err)
		}
	}
	if _, err := render(t, map[string]any{"core.databaseSecret": "x", "image.server": "registry.example.com/wemanageit/server:1", "image.allowTags": true}); err != nil {
		t.Error(err)
	}
	with := func(more map[string]any) map[string]any {
		all := map[string]any{}
		for _, m := range []map[string]any{database, more} {
			for k, v := range m {
				all[k] = v
			}
		}
		return all
	}
	for name, set := range map[string]map[string]any{
		"defaults": database,
		"everything": with(map[string]any{
			"ingress.enabled": true, "ingress.className": "nginx", "ingress.tlsSecret": "tls", "backupAgent.enabled": true, "backupAgent.commands": true,
			"backupAgent.caFingerprint": "AB:CD", "backupAgent.nodeSelector": map[string]any{"disk": "ssd"}, "core.resources": map[string]any{"requests": map[string]any{"cpu": "1"}},
			"core.edition": "status", "core.extraEnv": map[string]any{"TLS_HOSTNAMES": "manage.example.com", "NUMBER": 5}, "core.nodeSelector": map[string]any{"disk": "ssd"},
			"image.pullSecrets": []any{"registry"},
		}),
		"own Valkey": with(map[string]any{"valkey.bundled": false, "valkey.address": "valkey:6379", "valkey.passwordSecret": "valkey", "valkey.tls": true}),
	} {
		kinds := map[string]int{}
		for file, text := range chart(t, set) {
			if strings.HasSuffix(file, ".txt") {
				continue
			}
			dec := yaml.NewDecoder(strings.NewReader(text))
			for {
				var d map[string]any
				if err := dec.Decode(&d); err != nil {
					if err.Error() != "EOF" {
						t.Fatalf("%s, %s: %v\n%s", name, file, err, text)
					}
					break
				}
				if d == nil {
					continue
				}
				kind, _ := d["kind"].(string)
				kinds[kind]++
				if kind != "Deployment" && kind != "DaemonSet" {
					continue
				}
				pod := d["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
				// None of them talks to the cluster's API.
				if pod["automountServiceAccountToken"] != false {
					t.Errorf("%s, %s: the pod gets a service account token", name, file)
				}
				for _, c := range pod["containers"].([]any) {
					c := c.(map[string]any)
					sec := c["securityContext"].(map[string]any)
					if sec["allowPrivilegeEscalation"] != false || sec["readOnlyRootFilesystem"] != true || !reflect.DeepEqual(sec["capabilities"].(map[string]any)["drop"], []any{"ALL"}) {
						t.Errorf("%s, %s: security context %v", name, file, sec)
					}
					if c["name"] == "core" && name == "everything" {
						env := fmt.Sprint(c["env"])
						for _, want := range []string{"name:WMI_EDITION value:status", "name:TLS_HOSTNAMES value:manage.example.com", "name:NUMBER value:5"} {
							if !strings.Contains(env, want) {
								t.Errorf("Core's environment lacks %s: %s", want, env)
							}
						}
					}
				}
			}
		}
		want := 2
		if name == "own Valkey" {
			want = 1
		}
		if kinds["Deployment"] != want || (kinds["DaemonSet"] == 1) != (name == "everything") || (kinds["Ingress"] == 1) != (name == "everything") {
			t.Errorf("%s: %v", name, kinds)
		}
	}
	// Valkey is the one Compose runs.
	image := regexp.MustCompile(`image: (valkey/valkey:\S+@sha256:[0-9a-f]{64})`)
	helm, compose := image.FindStringSubmatch(read(t, "helm/wemanageit/values.yaml")), image.FindStringSubmatch(read(t, "../compose.yaml"))
	if helm == nil || compose == nil || helm[1] != compose[1] {
		t.Errorf("the chart runs %v, compose.yaml %v", helm, compose)
	}
}

// TestReleaseJob keeps what docs/RELEASES.md promises of a release in the
// job that makes it.
func TestReleaseJob(t *testing.T) {
	var ci map[string]any
	if err := yaml.Unmarshal([]byte(read(t, "../.gitlab-ci.yml")), &ci); err != nil {
		t.Fatal(err)
	}
	job := ci["release"].(map[string]any)
	if sbom, _ := job["variables"].(map[string]any)["SBOM_IMAGE"].(string); !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(sbom) {
		t.Errorf("the SBOM scanner %q is not pinned", sbom)
	}
	script := fmt.Sprint(job["script"])
	at := -1
	for _, step := range []string{"--provenance=mode=min --sbom=\"generator=$SBOM_IMAGE\"", "index=$(sh scripts/release-check-index.sh", "scripts/release-files.sh release", "scripts/release-sign.sh release", "release publish"} {
		next := strings.Index(script, step)
		if next <= at {
			t.Errorf("%q is missing or out of order", step)
		}
		at = next
	}
	if !strings.Contains(fmt.Sprint(job["artifacts"]), "release/files/") {
		t.Error("the installer and packages are not kept")
	}
}

// TestComposeFiles keeps every Compose file closed unless somebody opens it:
// ports on this host only, no Docker socket for Core, images by digest or
// from the registry the person names.
func TestComposeFiles(t *testing.T) {
	files, _ := filepath.Glob("../compose*.yaml")
	if len(files) < 8 {
		t.Fatalf("Compose files %v", files)
	}
	for _, f := range files {
		name := filepath.Base(f)
		var c struct {
			Services map[string]struct {
				Image    string
				Ports    []string
				Volumes  []string
				Profiles []string
			}
		}
		if err := yaml.Unmarshal([]byte(read(t, f)), &c); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for service, s := range c.Services {
			if s.Image != "" && !strings.HasPrefix(s.Image, "${WMI_REGISTRY:") && !strings.Contains(s.Image, "@sha256:") && !strings.HasPrefix(s.Image, "${CADDY_IMAGE:?") {
				t.Errorf("%s: %s runs %s", name, service, s.Image)
			}
			// A registry may name them <prefix>server instead of server.
			if strings.HasPrefix(s.Image, "${WMI_REGISTRY:") && !strings.Contains(s.Image, "}/${WMI_IMAGE_PREFIX:-}") {
				t.Errorf("%s: %s ignores WMI_IMAGE_PREFIX: %s", name, service, s.Image)
			}
			for _, p := range s.Ports {
				// The demo is meant for everyone, behind its own proxy.
				if name != "compose.demo.yaml" && !strings.HasPrefix(p, "${WMI_BIND:-127.0.0.1}:") {
					t.Errorf("%s: %s publishes %s everywhere", name, service, p)
				}
			}
			for _, v := range s.Volumes {
				if strings.Contains(v, "docker.sock") && name != "compose.docker.yaml" && service != "agent" {
					t.Errorf("%s gives %s the Docker socket", name, service)
				}
			}
			if service == "agent" && name != "compose.agent.yaml" && len(s.Profiles) == 0 {
				t.Errorf("%s starts the agent, which has the Docker socket, by itself", name)
			}
		}
	}
	if !strings.Contains(read(t, "../compose.docker.yaml"), "WARNING") {
		t.Error("compose.docker.yaml does not warn")
	}
	if regexp.MustCompile(`(?m)^\s*- /var/run/docker\.sock`).MatchString(read(t, "swarm/stack.yaml")) {
		t.Error("the Swarm stack gives Core the Docker socket")
	}
}

// TestRootScripts keeps test hooks out of scripts people run as root: under
// sudo -E, or from a shell with odd variables, the environment must not choose
// paths, skip checks or change waits.
func TestRootScripts(t *testing.T) {
	// The onboarding key is an input: it must not be on a command line.
	inputs := map[string]bool{"WMI_ONBOARDING_KEY": true}
	hook := regexp.MustCompile(`\$\{?(WMI_[A-Z_]+)`)
	compose := regexp.MustCompile(`(?s)cat <<'WMI_COMPOSE_END'.*?\nWMI_COMPOSE_END\n`)
	for _, f := range []string{"install/install.sh", "packages/agent/agent-files.sh", "packages/agent/wemanageit-agent-setup", "proxmox/wemanageit-lxc.sh"} {
		for i, line := range strings.Split(compose.ReplaceAllString(read(t, f), ""), "\n") {
			for _, m := range hook.FindAllStringSubmatch(line, -1) {
				if !inputs[m[1]] {
					t.Errorf("%s:%d reads %s from the environment", f, i+1, m[1])
				}
			}
		}
	}
}
