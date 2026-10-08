package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
)

func TestSharedValuesContainerSnapshotsAndRoles(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	cm := &containers.Module{DB: m.DB, Jobs: m.Jobs, Environments: m.Environments}
	cm.Register(h)
	stackRequest(t, h, u, "PUT", "/api/shared-values/TOKEN", map[string]any{"value": "shared-secret-original", "secret": true, "version": 0}, 200)
	stackRequest(t, h, u, "PUT", "/api/shared-values/REGION", map[string]any{"value": "ca-central", "secret": false, "version": 0}, 200)
	listed := stackRequest(t, h, u, "GET", "/api/shared-values", nil, 200)
	if bytes.Contains(listed, []byte("shared-secret-original")) || !bytes.Contains(listed, []byte("ca-central")) {
		t.Fatal("secret visibility incorrect")
	}
	input := map[string]any{"name": "bound-app", "image": "nginx", "restart": "no", "env": []string{"TOKEN=overridden", "LOCAL=literal"}, "bindings": map[string]string{"TOKEN": "TOKEN", "TOKEN_COPY": "TOKEN", "REGION": "REGION"}}
	raw := stackRequest(t, h, u, "POST", "/api/environments/"+env+"/containers", input, 202)
	if bytes.Contains(raw, []byte("shared-secret-original")) {
		t.Fatal("queued response leaks secret")
	}
	var j jobs.Job
	_ = json.Unmarshal(raw, &j)
	var sealed string
	if err := m.DB.QueryRow(ctx, "SELECT payload FROM jobs WHERE id=$1", j.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "shared-secret-original") {
		t.Fatal("plaintext snapshot")
	}
	clear, err := m.Vault.Open(sealed)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Config struct {
			Env    []string
			Labels map[string]string
		}
	}
	if json.Unmarshal([]byte(clear), &payload) != nil {
		t.Fatal("bad payload")
	}
	joined := strings.Join(payload.Config.Env, "\n")
	if !strings.Contains(joined, "TOKEN=shared-secret-original") || !strings.Contains(joined, "TOKEN_COPY=shared-secret-original") || !strings.Contains(joined, "REGION=ca-central") || strings.Contains(joined, "overridden") {
		t.Fatal("binding resolution failed")
	}
	labels, _ := json.Marshal(payload.Config.Labels)
	if bytes.Contains(labels, []byte("shared-secret-original")) {
		t.Fatal("secret in labels")
	}
	stackRequest(t, h, u, "PUT", "/api/shared-values/TOKEN", map[string]any{"value": "rotated-secret", "secret": true, "version": 1}, 200)
	stackRequest(t, h, u, "PUT", "/api/shared-values/TOKEN", map[string]any{"value": "stale", "secret": true, "version": 1}, 409)
	stackRequest(t, h, u, "DELETE", "/api/shared-values/TOKEN", map[string]int{"version": 2}, 200)
	stackRequest(t, h, u, "POST", "/api/environments/"+env+"/containers", input, 400)
	retained, _ := m.Vault.Open(sealed)
	if retained != clear {
		t.Fatal("accepted snapshot changed")
	}
	for _, role := range []string{"viewer", "operator"} {
		actor := u
		actor.Role = role
		for _, route := range []struct{ method, path string }{{"GET", "/api/shared-values"}, {"PUT", "/api/shared-values/OTHER"}, {"DELETE", "/api/shared-values/REGION"}, {"POST", "/api/environments/" + env + "/containers"}} {
			stackRequest(t, h, actor, route.method, route.path, input, 403)
		}
	}
}
func TestSharedBuildValuesReachAgentAndOutputIsMasked(t *testing.T) {
	secret := "build-secret-token"
	opts := ExecutionOptions{Configuration: Configuration{Source: "host", HostFiles: []string{"/srv/app/compose.yaml"}, Bindings: map[string]string{"NPM_TOKEN": "NPM_TOKEN"}, Arguments: map[string][]string{"deploy": {"--build"}}}, Variables: map[string]string{"NPM_TOKEN": secret}}
	m := &Module{Environments: &environments.Module{AgentComposeV2: func(ctx context.Context, id, action, name, definition string, raw []byte, out io.Writer) error {
		var got ExecutionOptions
		if json.Unmarshal(raw, &got) != nil || got.Variables["NPM_TOKEN"] != secret || got.Configuration.Arguments["deploy"][0] != "--build" {
			t.Fatal("build bindings not delivered")
		}
		io.WriteString(out, "output: build-secret-")
		io.WriteString(out, "token\n")
		return errors.New("build failed with " + secret)
	}}}
	raw, _ := json.Marshal(opts)
	var out bytes.Buffer
	err := m.ExecuteBundle(context.Background(), "deploy", "app", "", raw, environments.Environment{Endpoint: "agent://worker"}, nil, &out)
	if err == nil || strings.Contains(err.Error(), secret) || strings.Contains(out.String(), secret) || !strings.Contains(out.String(), "[REDACTED]") {
		t.Fatal("agent output or error leaked", err, out.String())
	}
}
