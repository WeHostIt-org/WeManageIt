package kubefake

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Helm is a small stand-in for the helm program, for tests: template
// renders {{ .Release.* }}, {{ .Chart.* }} and {{ .Values.* }} in a chart's
// templates; upgrade --install applies them to the cluster in KUBECONFIG
// with server-side apply and records a Helm release Secret; uninstall
// deletes them. Documents marked "# install-only" render only at install,
// as a chart's lookups against the live cluster would, and --post-renderer
// replaces the install's render with what the post-renderer prints. It
// returns the exit code.
func Helm(args []string, stdout, stderr io.Writer) int {
	if err := helm(args, stdout); err != nil {
		fmt.Fprintln(stderr, "Error:", err)
		return 1
	}
	return 0
}

type chart struct {
	Name, Version, AppVersion string
	Values                    map[string]any
	Templates                 map[string]string
}

func helm(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("no command")
	}
	cmd, flags, pos := args[0], map[string]string{}, []string{}
	var postArgs []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--install" || a == "--include-crds" || a == "--no-hooks":
			flags[a] = "true"
		case a == "--post-renderer-args" && i+1 < len(args):
			postArgs = append(postArgs, args[i+1])
			i++
		case strings.HasPrefix(a, "--"):
			if i+1 < len(args) {
				flags[a] = args[i+1]
				i++
			}
		default:
			pos = append(pos, a)
		}
	}
	ns := flags["--namespace"]
	switch cmd {
	case "template", "upgrade":
		if len(pos) != 2 {
			return fmt.Errorf("%s needs a release and a chart", cmd)
		}
		c, err := loadChart(pos[1])
		if err != nil {
			return err
		}
		values := c.Values
		if f := flags["--values"]; f != "" {
			raw, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			var over map[string]any
			if err := yaml.Unmarshal(raw, &over); err != nil {
				return err
			}
			values = deepMerge(values, over)
		}
		manifest := render(c, pos[0], ns, values, cmd == "upgrade")
		if cmd == "template" {
			fmt.Fprint(out, manifest)
			return nil
		}
		if pr := flags["--post-renderer"]; pr != "" {
			post := exec.Command(pr, postArgs...)
			post.Stdin, post.Stderr = strings.NewReader(manifest), os.Stderr
			rendered, err := post.Output()
			if err != nil {
				return fmt.Errorf("error while running post render on files: %w", err)
			}
			manifest = string(rendered)
		}
		k, err := kubeClient()
		if err != nil {
			return err
		}
		return k.install(pos[0], ns, c, values, manifest, out)
	case "uninstall":
		k, err := kubeClient()
		if err != nil {
			return err
		}
		return k.uninstall(pos[0], ns, out)
	}
	return fmt.Errorf("unknown command %q", cmd)
}

func loadChart(p string) (chart, error) {
	c := chart{Values: map[string]any{}, Templates: map[string]string{}}
	files := map[string][]byte{}
	if strings.HasSuffix(p, ".tgz") {
		raw, err := os.ReadFile(p)
		if err != nil {
			return c, err
		}
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return c, err
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return c, err
			}
			_, rel, _ := strings.Cut(h.Name, "/")
			b, _ := io.ReadAll(tr)
			files[rel] = b
		}
	} else {
		err := filepath.Walk(p, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(p, path)
			b, err := os.ReadFile(path)
			files[filepath.ToSlash(rel)] = b
			return err
		})
		if err != nil {
			return c, err
		}
	}
	var meta struct{ Name, Version, AppVersion string }
	if err := yaml.Unmarshal(files["Chart.yaml"], &meta); err != nil || meta.Name == "" {
		return c, fmt.Errorf("no Chart.yaml")
	}
	c.Name, c.Version, c.AppVersion = meta.Name, meta.Version, meta.AppVersion
	_ = yaml.Unmarshal(files["values.yaml"], &c.Values)
	if c.Values == nil {
		c.Values = map[string]any{}
	}
	for name, b := range files {
		if strings.HasPrefix(name, "templates/") && (strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")) {
			c.Templates[name] = string(b)
		}
	}
	return c, nil
}

func deepMerge(base, over map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = deepMerge(bm, om)
				continue
			}
		}
		out[k] = v
	}
	return out
}

var placeholder = regexp.MustCompile(`\{\{-?\s*\.([A-Za-z]+(?:\.[A-Za-z0-9_]+)*)\s*-?\}\}`)

func render(c chart, release, ns string, values map[string]any, install bool) string {
	names := make([]string, 0, len(c.Templates))
	for n := range c.Templates {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		if !install && strings.Contains(c.Templates[n], "# install-only") {
			continue
		}
		body := placeholder.ReplaceAllStringFunc(c.Templates[n], func(m string) string {
			path := strings.Split(placeholder.FindStringSubmatch(m)[1], ".")
			switch path[0] {
			case "Release":
				if len(path) > 1 && path[1] == "Namespace" {
					return ns
				}
				return release
			case "Chart":
				if len(path) > 1 && path[1] == "AppVersion" {
					return c.AppVersion
				}
				if len(path) > 1 && path[1] == "Name" {
					return c.Name
				}
				return c.Version
			case "Values":
				var cur any = values
				for _, p := range path[1:] {
					mm, _ := cur.(map[string]any)
					cur = mm[p]
				}
				if cur == nil {
					return ""
				}
				return fmt.Sprint(cur)
			}
			return m
		})
		fmt.Fprintf(&b, "---\n# Source: %s/%s\n%s\n", c.Name, n, strings.TrimSpace(body))
	}
	return b.String()
}

type client struct {
	server string
	token  string
	http   *http.Client
}

func kubeClient() (*client, error) {
	raw, err := os.ReadFile(os.Getenv("KUBECONFIG"))
	if err != nil {
		return nil, fmt.Errorf("Kubernetes cluster unreachable: no kubeconfig")
	}
	var cfg struct {
		Clusters []struct {
			Cluster struct {
				Server string `yaml:"server"`
				CA     string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct {
				Token string `yaml:"token"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil || len(cfg.Clusters) == 0 || len(cfg.Users) == 0 {
		return nil, fmt.Errorf("invalid kubeconfig")
	}
	pool := x509.NewCertPool()
	ca, _ := base64.StdEncoding.DecodeString(cfg.Clusters[0].Cluster.CA)
	pool.AppendCertsFromPEM(ca)
	return &client{server: cfg.Clusters[0].Cluster.Server, token: cfg.Users[0].User.Token,
		http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}}, nil
}

func (k *client) do(method, path, ct string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, k.server+path, r)
	req.Header.Set("Authorization", "Bearer "+k.token)
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	res, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s", method, path, data)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// objectPath finds an object's API path for the kinds charts in tests use.
func objectPath(o map[string]any, ns string) string {
	api, _ := o["apiVersion"].(string)
	kind, _ := o["kind"].(string)
	name, _ := o["metadata"].(map[string]any)["name"].(string)
	plural := strings.ToLower(kind) + "s"
	if kind == "Ingress" {
		plural = "ingresses"
	}
	base := "/apis/" + api
	if api == "v1" {
		base = "/api/v1"
	}
	return base + "/namespaces/" + ns + "/" + plural + "/" + url.PathEscape(name)
}

func manifestDocs(manifest string) []map[string]any {
	out := []map[string]any{}
	dec := yaml.NewDecoder(strings.NewReader(manifest))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc != nil {
			b, _ := json.Marshal(doc)
			var clean map[string]any
			_ = json.Unmarshal(b, &clean)
			out = append(out, clean)
		}
	}
	return out
}

// EncodeRelease encodes a release record as Helm's Secret data does.
func EncodeRelease(rec map[string]any) string {
	raw, _ := json.Marshal(rec)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(raw)
	zw.Close()
	return base64.StdEncoding.EncodeToString(gz.Bytes())
}

func decodeRelease(data string) map[string]any {
	inner, _ := base64.StdEncoding.DecodeString(data)
	outer, err := base64.StdEncoding.DecodeString(string(inner))
	if err != nil {
		return nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(outer))
	if err != nil {
		return nil
	}
	raw, _ := io.ReadAll(zr)
	var rec map[string]any
	_ = json.Unmarshal(raw, &rec)
	return rec
}

type releaseSecret struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Data map[string]string `json:"data"`
}

func (k *client) releases(name, ns string) ([]releaseSecret, error) {
	var list struct {
		Items []releaseSecret `json:"items"`
	}
	err := k.do("GET", "/api/v1/namespaces/"+ns+"/secrets?labelSelector="+url.QueryEscape("owner=helm,name="+name), "", nil, &list)
	return list.Items, err
}

func (k *client) install(name, ns string, c chart, values map[string]any, manifest string, out io.Writer) error {
	for _, o := range manifestDocs(manifest) {
		md := o["metadata"].(map[string]any)
		labels, _ := md["labels"].(map[string]any)
		if labels == nil {
			labels = map[string]any{}
		}
		labels["app.kubernetes.io/managed-by"] = "Helm"
		md["labels"] = labels
		ann, _ := md["annotations"].(map[string]any)
		if ann == nil {
			ann = map[string]any{}
		}
		ann["meta.helm.sh/release-name"], ann["meta.helm.sh/release-namespace"] = name, ns
		md["annotations"] = ann
		md["namespace"] = ns
		if err := k.do("PATCH", objectPath(o, ns)+"?fieldManager=helm&force=true", "application/apply-patch+yaml", o, nil); err != nil {
			return err
		}
	}
	existing, err := k.releases(name, ns)
	if err != nil {
		return err
	}
	version := 1
	for _, s := range existing {
		rec := decodeRelease(s.Data["release"])
		if rec == nil {
			continue
		}
		if v, ok := rec["version"].(float64); ok && int(v) >= version {
			version = int(v) + 1
		}
		info, _ := rec["info"].(map[string]any)
		if info["status"] == "deployed" {
			info["status"] = "superseded"
			data := base64.StdEncoding.EncodeToString([]byte(EncodeRelease(rec)))
			_ = k.do("PATCH", "/api/v1/namespaces/"+ns+"/secrets/"+s.Metadata.Name, "application/merge-patch+json", map[string]any{"data": map[string]any{"release": data}}, nil)
		}
	}
	config := map[string]any{}
	if f := values; f != nil {
		config = f
	}
	rec := map[string]any{"name": name, "namespace": ns, "version": version,
		"info":     map[string]any{"status": "deployed", "last_deployed": time.Now().UTC(), "description": map[bool]string{true: "Install complete", false: "Upgrade complete"}[version == 1]},
		"chart":    map[string]any{"metadata": map[string]any{"name": c.Name, "version": c.Version, "appVersion": c.AppVersion}},
		"config":   config,
		"manifest": manifest}
	secret := map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "helm.sh/release.v1",
		"metadata": map[string]any{"name": fmt.Sprintf("sh.helm.release.v1.%s.v%d", name, version), "labels": map[string]any{"owner": "helm", "name": name, "version": fmt.Sprint(version), "status": "deployed"}},
		"data":     map[string]any{"release": base64.StdEncoding.EncodeToString([]byte(EncodeRelease(rec)))}}
	if err := k.do("POST", "/api/v1/namespaces/"+ns+"/secrets", "application/json", secret, nil); err != nil {
		return err
	}
	fmt.Fprintf(out, "Release %q has been upgraded. Happy Helming!\nREVISION: %d\n", name, version)
	return nil
}

func (k *client) uninstall(name, ns string, out io.Writer) error {
	existing, err := k.releases(name, ns)
	if err != nil {
		return err
	}
	latest, version := map[string]any(nil), 0
	for _, s := range existing {
		rec := decodeRelease(s.Data["release"])
		if v, ok := rec["version"].(float64); ok && int(v) > version {
			latest, version = rec, int(v)
		}
	}
	if latest == nil {
		return fmt.Errorf("uninstall: Release not loaded: %s: release: not found", name)
	}
	manifest, _ := latest["manifest"].(string)
	for _, o := range manifestDocs(manifest) {
		_ = k.do("DELETE", objectPath(o, ns), "", nil, nil)
	}
	for _, s := range existing {
		_ = k.do("DELETE", "/api/v1/namespaces/"+ns+"/secrets/"+s.Metadata.Name, "", nil, nil)
	}
	fmt.Fprintf(out, "release %q uninstalled\n", name)
	return nil
}
