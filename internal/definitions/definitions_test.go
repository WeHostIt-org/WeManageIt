package definitions

import (
	"os"
	"strings"
	"testing"
)

func TestFilesRoundTrip(t *testing.T) {
	secret := "s"
	value := "eu"
	b := Bundle{Items: []Item{
		{Kind: "action", Name: "Report Builder", Folder: "ops", Spec: map[string]any{"runtime": "python", "script": "def main():\n    return 1\n", "settings": map[string]any{"timeoutSeconds": float64(30)}}},
		{Kind: "app", Name: "dash", Spec: map[string]any{"path": "dash", "framework": "vanilla", "files": map[string]any{"index.html": "<h1>x</h1>", "src/a.js": "1"}}},
		{Kind: "schedule", Name: "nightly", Spec: map[string]any{"expression": "0 3 * * *", "action": "Report Builder", "enabled": true}},
	}, Variables: []Variable{{Name: "REGION", Value: &value}, {Name: "TOKEN", Secret: true, Value: &secret}}}
	files := ToFiles(b)
	if string(files["actions/report-builder.py"]) != "def main():\n    return 1\n" || !strings.Contains(string(files["actions/report-builder.yaml"]), "scriptFile: report-builder.py") {
		t.Fatalf("action files %v", files)
	}
	if string(files["apps/dash/files/src/a.js"]) != "1" || strings.Contains(string(files["variables.yaml"]), "s\n") {
		t.Fatalf("files %v", files)
	}
	back, err := FromFiles(files, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Items) != 3 {
		t.Fatalf("items %+v", back.Items)
	}
	for i := range b.Items {
		if back.Items[i].Hash() != b.Items[i].Hash() {
			t.Fatalf("%s changed:\n%s\n%s", b.Items[i].Key(), Text(b.Items[i]), Text(back.Items[i]))
		}
	}
	if len(back.Variables) != 2 || *back.Variables[0].Value != "eu" || back.Variables[1].Value != nil {
		t.Fatalf("variables %+v", back.Variables)
	}
}

func TestLint(t *testing.T) {
	files := map[string][]byte{
		"schedules/bad.yaml":  []byte("name: bad\nexpresion: '* * * * *'\naction: missing\n"),
		"flows/broken.yaml":   []byte("name: broken\ndefinition: [\n"),
		"actions/a.yaml":      []byte("name: a\nruntime: deno\nscriptFile: a.ts\n"),
		"triggers/t.yaml":     []byte("name: t\nkind: eventgrid\naction: a\nsecret: NOPE\n"),
		"variables.prod.yaml": []byte("X:\n  value: 1\n"),
	}
	var got []string
	for _, p := range Lint(files, "prod", nil) {
		got = append(got, p.String())
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"schedules/bad.yaml:2: expresion is not a setting of a schedule", "set expression (cron) or runAt", "the action missing is not defined",
		"flows/broken.yaml", "actions/a.yaml:3: the script file a.ts is missing", "the shared secret NOPE is not listed"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in\n%s", want, all)
		}
	}
	if p := Lint(map[string][]byte{"actions/a.yaml": []byte("name: a\nruntime: deno\nscriptFile: a.ts\n"), "actions/a.ts": []byte("x")}, "", nil); len(p) != 0 {
		t.Fatal(p)
	}
	if Diff("a\nb\nc\n", "a\nx\nc\n") != "  a\n- b\n+ x\n  c\n" {
		t.Fatal(Diff("a\nb\nc\n", "a\nx\nc\n"))
	}
}

func TestEditorSchemasFresh(t *testing.T) {
	for name, want := range EditorSchemas() {
		got, err := os.ReadFile("../../clients/vscode/schemas/" + name)
		if err != nil || string(got) != string(want) {
			t.Fatalf("clients/vscode/schemas/%s is stale; run go run ./cmd/clients", name)
		}
	}
}
