package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/cli"
)

// TestKubernetesOperator reconciles a WeManageIt custom resource from a
// fake Kubernetes API into a real Core: it reads the API key Secret,
// applies the configuration, records the outcome in the resource's
// status, skips resources it already applied until they change or the
// resync is due, and reports configurations Core refuses.
func TestKubernetesOperator(t *testing.T) {
	f := newInfraFixture(t, "operator", nil)
	var key struct{ Key string }
	f.decode(f.call(f.admin, "POST", "/api/me/api-keys", map[string]any{"name": "operator", "role": "admin", "days": 1}, 201), &key)

	var mu sync.Mutex
	generation, observed, lastApplied := int64(2), int64(0), ""
	config := map[string]any{"executions": map[string]any{"concurrency": 5}, "workerGroups": []any{map[string]any{"name": "gpu", "tags": []any{"gpu"}, "concurrency": 2}}}
	var statuses []map[string]any
	var token string
	k8s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		token = r.Header.Get("Authorization")
		switch {
		case r.Method == "GET" && r.URL.Path == "/apis/wemanageit.io/v1/namespaces/team/wemanageits":
			item := map[string]any{"metadata": map[string]any{"name": "production", "namespace": "team", "generation": generation},
				"spec":   map[string]any{"core": map[string]any{"url": f.srv.URL, "apiKeySecretRef": map[string]any{"name": "wmi-key", "key": "key"}}, "config": config},
				"status": map[string]any{"observedGeneration": observed, "lastApplied": lastApplied}}
			json.NewEncoder(w).Encode(map[string]any{"items": []any{item}})
		case r.Method == "GET" && r.URL.Path == "/api/v1/namespaces/team/secrets/wmi-key":
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"key": base64.StdEncoding.EncodeToString([]byte(key.Key))}})
		case r.Method == "PATCH" && r.URL.Path == "/apis/wemanageit.io/v1/namespaces/team/wemanageits/production/status":
			if r.Header.Get("Content-Type") != "application/merge-patch+json" {
				w.WriteHeader(415)
				return
			}
			var body map[string]map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			statuses = append(statuses, body["status"])
			if a, ok := body["status"]["lastApplied"].(string); ok {
				lastApplied = a
			}
			if g, ok := body["status"]["observedGeneration"].(float64); ok {
				observed = int64(g)
			}
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"kind":"Status","message":"not found"}`)
		}
	}))
	defer k8s.Close()
	tokenFile := filepath.Join(t.TempDir(), "token")
	os.WriteFile(tokenFile, []byte("k8s-sa-token\n"), 0o600)
	run := func() (int, string, string) {
		var out, errs bytes.Buffer
		c := &cli.CLI{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, Getenv: func(string) string { return "" }}
		ctx, cancel := context.WithTimeout(f.ctx, time.Minute)
		defer cancel()
		return c.Run(ctx, []string{"operator", "--once", "--namespace", "team", "--kube-url", k8s.URL, "--kube-token-file", tokenFile}), out.String(), errs.String()
	}
	code, out, errs := run()
	if code != 0 || !strings.Contains(out, "team/production: applied 2 changes") || token != "Bearer k8s-sa-token" {
		t.Fatalf("first reconcile: %d %q %q", code, out, errs)
	}
	var jobs struct{ Concurrency int }
	f.decode(f.call(f.admin, "GET", "/api/jobs/settings", nil, 200), &jobs)
	if jobs.Concurrency != 5 {
		t.Fatalf("concurrency %d", jobs.Concurrency)
	}
	mu.Lock()
	cond := statuses[0]["conditions"].([]any)[0].(map[string]any)
	if len(statuses) != 1 || statuses[0]["observedGeneration"] != 2.0 || cond["status"] != "True" || cond["message"] != "applied 2 changes" {
		t.Fatalf("status %+v", statuses)
	}
	mu.Unlock()

	// Applied and unchanged: nothing to do until the resync is due.
	code, out, _ = run()
	mu.Lock()
	n := len(statuses)
	mu.Unlock()
	if code != 0 || n != 1 || out != "" {
		t.Fatalf("second reconcile %d %q (%d statuses)", code, out, n)
	}

	// A changed resource Core refuses is reported in its status.
	mu.Lock()
	generation = 3
	config = map[string]any{"executions": map[string]any{"concurrency": 5, "workers": 9}}
	mu.Unlock()
	code, _, errs = run()
	mu.Lock()
	last := statuses[len(statuses)-1]
	cond = last["conditions"].([]any)[0].(map[string]any)
	mu.Unlock()
	if code != 1 || cond["status"] != "False" || cond["reason"] != "ApplyFailed" || !strings.Contains(cond["message"].(string), "spec.executions.workers is not a setting") {
		t.Fatalf("refused %d %q %+v", code, errs, cond)
	}
}

// TestOperatorManifests checks the operator's manifests fit together: the
// CRD's names, the Role's rules for what the operator reads and writes,
// the binding, the Deployment running wmi operator, and an example that
// names what the CRD requires.
func TestOperatorManifests(t *testing.T) {
	docs := map[string]map[string]any{}
	for _, name := range []string{"crd.yaml", "operator.yaml", "example.yaml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "operator", name))
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		for {
			var d map[string]any
			if err := dec.Decode(&d); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			docs[d["kind"].(string)] = d
		}
	}
	crd := docs["CustomResourceDefinition"]
	spec := crd["spec"].(map[string]any)
	if spec["group"] != "wemanageit.io" || spec["names"].(map[string]any)["plural"] != "wemanageits" || crd["metadata"].(map[string]any)["name"] != "wemanageits.wemanageit.io" {
		t.Fatalf("crd %v", spec)
	}
	rules, _ := json.Marshal(docs["Role"]["rules"])
	for _, want := range []string{`"wemanageits/status"`, `"secrets"`, `"patch"`, `"list"`} {
		if !strings.Contains(string(rules), want) {
			t.Fatalf("role lacks %s: %s", want, rules)
		}
	}
	if docs["RoleBinding"]["roleRef"].(map[string]any)["name"] != "wemanageit-operator" {
		t.Fatal("binding")
	}
	deploy, _ := json.Marshal(docs["Deployment"])
	if !strings.Contains(string(deploy), `"command":["/usr/local/bin/wmi","operator"]`) || !strings.Contains(string(deploy), `"serviceAccountName":"wemanageit-operator"`) {
		t.Fatalf("deployment %s", deploy)
	}
	example := docs["WeManageIt"]["spec"].(map[string]any)
	core := example["core"].(map[string]any)
	if core["url"] == nil || core["apiKeySecretRef"] == nil || example["config"] == nil {
		t.Fatalf("example %v", example)
	}
}
