package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/pluginkit"
)

// TestPluginTemplates checks every template wmi plugin init writes is a
// valid plugin, with its types and schema.
func TestPluginTemplates(t *testing.T) {
	for _, tpl := range PluginTemplates {
		dir := filepath.Join(t.TempDir(), "my-plugin")
		c := &CLI{Stdout: &bytes.Buffer{}}
		if err := c.pluginInit(dir, "dev.example.my-plugin", "My Plugin", tpl); err != nil {
			t.Fatalf("%s: %v", tpl, err)
		}
		b, err := pluginkit.Load(os.DirFS(dir))
		if err != nil {
			t.Fatalf("%s: %v", tpl, err)
		}
		if b.Manifest.ID != "dev.example.my-plugin" || b.Manifest.Schema != "./plugin.schema.json" {
			t.Fatalf("%s: %+v", tpl, b.Manifest)
		}
		if tpl != "page" && (b.Manifest.API != 7 || len(b.Manifest.Nodes) == 0) {
			t.Fatalf("%s: no nodes", tpl)
		}
		for _, f := range []string{"plugin.schema.json", "handlers/wmi-plugin.d.ts"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Fatalf("%s: %v", tpl, err)
			}
		}
		if err := c.pluginInit(dir, "", "", tpl); err == nil {
			t.Fatalf("%s: init over an existing plugin", tpl)
		}
	}
	var schema map[string]any
	if err := json.Unmarshal(pluginSchema, &schema); err != nil {
		t.Fatalf("plugin.schema.json: %v", err)
	}
	if err := (&CLI{Stdout: &bytes.Buffer{}}).pluginInit(t.TempDir(), "", "X", "nope"); err == nil || !strings.Contains(err.Error(), "node-handler") {
		t.Fatalf("unknown template: %v", err)
	}
}

// TestPluginNodeRun prints a declarative operation's request with the
// credential's secret redacted.
func TestPluginNodeRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "rec")
	c := &CLI{Stdout: &bytes.Buffer{}}
	if err := c.pluginInit(dir, "dev.example.rec", "Records", "node"); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "input.json")
	raw, _ := json.Marshal(NodeRunInput{
		Parameters: map[string]any{"title": "{{ $json.name }} ticket", "notes": "n"},
		Items:      []map[string]any{{"name": "First"}, {"name": "Second"}},
		Credential: map[string]any{"key": "sk-very-secret"},
	})
	if err := os.WriteFile(input, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	c.Stdout = out
	if err := c.pluginNode(context.Background(), dir, "record", "create", input, false); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"Item 0: POST https://api.example.com/v1/records", `"title":"First ticket"`, `"title":"Second ticket"`, "X-Api-Key: [redacted]", "Not sent"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "sk-very-secret") {
		t.Fatalf("the secret was printed:\n%s", got)
	}
	out.Reset()
	raw, _ = json.Marshal(NodeRunInput{Parameters: map[string]any{"id": "a/b"}})
	_ = os.WriteFile(input, raw, 0o600)
	if err := c.pluginNode(context.Background(), dir, "record", "get", input, false); err != nil || !strings.Contains(out.String(), "GET https://api.example.com/v1/records/a%2Fb") {
		t.Fatalf("path parameter: %v\n%s", err, out.String())
	}
	if err := c.pluginNode(context.Background(), dir, "record", "nope", input, false); err == nil || !strings.Contains(err.Error(), "list, get, create") {
		t.Fatalf("unknown operation: %v", err)
	}
}
