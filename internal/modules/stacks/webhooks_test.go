package stacks

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWebhookRefreshPreservesSettingsAndRejectsStaleVersions(t *testing.T) {
	m, h, u, env := stackFixture(t)
	ctx := context.Background()
	var result struct {
		ID      string
		Version int
	}
	json.Unmarshal(stackRequest(t, h, u, "POST", "/api/stacks", map[string]any{"name": "web", "environmentId": env, "definition": "services: {}", "configuration": Configuration{Source: "editor", EnvFile: "TOKEN=secret", Files: []ComposeFile{{Name: "override.yaml", Content: "services: {}"}}}}, 200), &result)
	if err := m.RefreshDefinition(ctx, result.ID, result.Version, "# refreshed\nservices: {}", u); err != nil {
		t.Fatal(err)
	}
	s, err := m.load(ctx, result.ID)
	if err != nil || s.Definition != "# refreshed\nservices: {}" || s.Configuration.EnvFile != "TOKEN=secret" || len(s.Configuration.Files) != 1 || s.Version != result.Version+1 {
		t.Fatal(s, err)
	}
	if m.RefreshDefinition(ctx, result.ID, result.Version, "services: {}", u) == nil {
		t.Fatal("overwrote newer definition")
	}
}
