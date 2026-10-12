package actions

import (
	"slices"
	"strings"
	"testing"
)

func TestParseWindmill(t *testing.T) {
	files := []WindmillFile{
		{"repo/f/ops/rotate_logs.ts", "import * as wmill from \"windmill-client\";\nimport { slug } from \"/f/shared/helpers.ts\";\nexport async function main(environment: string, retention_days = 14, dry_run = true) {\n  const v = await wmill.getVariable(\"f/ops/token\");\n  return { environment, retention_days, dry_run };\n}\n"},
		{"repo/f/ops/rotate_logs.script.yaml", "summary: Rotate logs\ndescription: Removes old log files\nlanguage: bun\nkind: script\ntag: high-mem\nschema:\n  $schema: https://json-schema.org/draft/2020-12/schema\n  type: object\n  order: [environment, retention_days, dry_run]\n  required: [environment]\n  properties:\n    environment:\n      type: string\n      description: Where to rotate\n      enum: [development, production]\n    retention_days:\n      type: integer\n      default: 14\n    dry_run:\n      type: boolean\n      default: true\n"},
		{"repo/f/ops/rotate_logs.script.lock", "{}"},
		{"repo/f/ops/check_disk.py", "from f.shared.helpers import slug\n\ndef main(path: str = \"/\"):\n    return path\n"},
		{"repo/f/ops/report.pg.sql", "-- database f/ops/db\n-- $1 limit = 10\nSELECT 1 LIMIT $1;\n"},
		{"repo/f/ops/report.script.yaml", "summary: Report\nlanguage: postgresql\nschema:\n  type: object\n  properties:\n    database:\n      type: object\n      format: resource-postgresql\n    limit:\n      type: integer\n"},
		{"repo/u/alice/check_disk.sh", "path=\"${1:-/}\"\ndf -h \"$path\"\n"},
		{"repo/f/ops/nightly.flow/flow.yaml", "summary: x"},
		{"repo/f/ops/db.resource.yaml", "value: {}"},
		{"repo/f/ops/query.gql", "{ a }"},
		{"repo/wmill.yaml", "defaultTs: bun"},
	}
	out := ParseWindmill(files)
	by := map[string]WindmillScript{}
	for _, s := range out.Scripts {
		by[s.Path] = s
	}
	if len(out.Scripts) != 4 {
		t.Fatalf("scripts = %d, want 4: %+v", len(out.Scripts), out.Scripts)
	}

	r := by["f/ops/rotate_logs"]
	if r.Runtime != "bun" || r.Folder != "ops" || r.Name != "rotate_logs" || r.Description != "Rotate logs — Removes old log files" {
		t.Fatalf("rotate_logs = %+v", r)
	}
	if !strings.Contains(r.Script, `from "./helpers.ts"`) {
		t.Fatalf("workspace import not rewritten: %s", r.Script)
	}
	if r.Schema == nil || !r.Schema.Main || !slices.Equal(r.Schema.Order, []string{"environment", "retention_days", "dry_run"}) {
		t.Fatalf("schema = %+v", r.Schema)
	}
	if p := r.Schema.Properties["environment"]; p.Description != "Where to rotate" || len(p.Enum) != 2 {
		t.Fatalf("environment input lost its Windmill details: %+v", p)
	}
	if err := r.Schema.Validate(); err != nil {
		t.Fatal(err)
	}
	if !hasWarning(r, "Windmill client (getVariable)") || !hasWarning(r, "high-mem") {
		t.Fatalf("warnings = %v", r.Warnings)
	}

	py := by["f/ops/check_disk"]
	if py.Runtime != "python" || !strings.Contains(py.Script, "from helpers import slug") {
		t.Fatalf("python = %+v", py)
	}

	sql := by["f/ops/report"]
	if sql.Runtime != "sql" || sql.Dialect != "postgresql" || strings.Contains(sql.Script, "-- database") {
		t.Fatalf("sql = %+v", sql)
	}
	if _, ok := sql.Schema.Properties["database"]; ok {
		t.Fatal("the SQL database resource should connect through Settings, not an input")
	}

	sh := by["u/alice/check_disk"]
	// Two scripts named check_disk: the later one is renamed.
	if sh.Runtime != "bash" || sh.Folder != "" || sh.Name != "u_check_disk" || !hasWarning(sh, "private space") {
		t.Fatalf("bash = %+v", sh)
	}

	reasons := map[string]string{}
	for _, s := range out.Skipped {
		reasons[s.Path] = s.Reason
	}
	for path, want := range map[string]string{
		"f/ops/nightly.flow/flow.yaml":  "A flow",
		"f/ops/db.resource.yaml":        "A resource",
		"f/ops/query.gql":               "GraphQL",
		"f/ops/rotate_logs.script.lock": "lockfile",
	} {
		if !strings.Contains(reasons[path], want) {
			t.Errorf("skipped %s = %q, want %q", path, reasons[path], want)
		}
	}
}

func TestWindmillMissingCode(t *testing.T) {
	out := ParseWindmill([]WindmillFile{{"f/a/b.script.yaml", "summary: x\nlanguage: python3\n"}})
	if len(out.Scripts) != 0 || len(out.Skipped) != 1 || !strings.Contains(out.Skipped[0].Reason, "missing") {
		t.Fatalf("%+v", out)
	}
}

func hasWarning(s WindmillScript, part string) bool {
	return slices.ContainsFunc(s.Warnings, func(w string) bool { return strings.Contains(w, part) })
}
