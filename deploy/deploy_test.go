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
		if strings.Contains(c.Repository, "@sha256:") {
			if !strings.Contains(compose, "image: "+c.Repository+"\n") {
				t.Errorf("%s runs %s, compose.yaml another", f, c.Repository)
			}
		} else if !strings.HasPrefix(c.Repository, "registry.example.com/wemanageit/") {
			t.Errorf("%s: %s is not pinned", f, c.Repository)
		}
		for _, v := range c.Config {
			if strings.Contains(v.Target, "PASSWORD") || v.Target == "DATABASE_URL" {
				if v.Mask != "true" || v.Required != "true" || v.Default != "" || v.Value != "" {
					t.Errorf("%s: %s must be asked for, hidden and without a default", f, v.Name)
				}
			}
		}
	}
}

// chart renders the Helm chart without helm: the few functions its
// templates use, over the default values with some replaced.
func chart(t *testing.T, set map[string]any) map[string]string {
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
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = b.String()
	}
	return out
}

func TestHelmChart(t *testing.T) {
	database := map[string]any{"core.databaseSecret": "wemanageit-database"}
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
	for _, step := range []string{"--provenance=mode=max --sbom=\"generator=$SBOM_IMAGE\"", "index=$(sh scripts/release-check-index.sh", "scripts/release-files.sh release", "scripts/release-sign.sh release", "release publish"} {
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
