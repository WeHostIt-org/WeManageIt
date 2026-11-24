package actions

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func summary(params []Param) string {
	var out []string
	for _, p := range params {
		s := p.Name + ":" + p.Type
		if p.Items != "" {
			s += "<" + p.Items + ">"
		}
		if p.Format != "" {
			s += "/" + p.Format
		}
		if len(p.Enum) > 0 {
			b, _ := json.Marshal(p.Enum)
			s += string(b)
		}
		if p.Default != nil {
			b, _ := json.Marshal(p.Default)
			s += "=" + string(b)
		}
		if p.Optional {
			s += "?"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestInfer(t *testing.T) {
	for _, c := range []struct{ runtime, script, want string }{
		{"deno", `import x from "y";
export async function main(host: string, port = 22, tags: string[] = [], mode: "fast" | "safe" = "safe",
  when?: Date, options: Record<string, number> = {}, verbose: boolean | undefined, ...rest: string[]) {
  return host;
}`, `host:string port:number=22 tags:array<string>=[] mode:string["fast","safe"]="safe" when:string/date-time? options:object={} verbose:boolean?`},
		{"node", `export default function main(count: Array<number>, cb = (a, b) => a > b) {}`, `count:array<number> cb:`},
		{"python", `import os

def helper(x): pass

def main(name: str, retries: int = 3, ratio: float = 0.5, dry_run: bool = False,
         tags: list[str] = [], extra: dict | None = None, level: Literal["info", "debug"] = "info", *args, **kwargs):
    return name`, `name:string retries:integer=3 ratio:number=0.5 dry_run:boolean=false tags:array<string>=[] extra:object? level:string["info","debug"]="info"`},
		{"php", `<?php function main(string $name, int $count = 2, ?array $items = null) { return $name; }`, `name:string count:integer=2 items:array?`},
		{"ruby", "def main(name, count = 2, enabled: true)\n  name\nend", `name: count:number=2`},
		{"bash", "#!/bin/bash\nhost=\"$1\"\nport=\"${2:-22}\"\n", `host:string port:string="22"`},
		{"sh", "#!/bin/sh\nhost=\"$1\"\nport=\"${2:-22}\"\n", `host:string port:string="22"`},
		{"powershell", "# Rotate logs\nparam(\n  [Parameter(Mandatory)][string]$Path,\n  [int]$Keep = 7,\n  [switch]$DryRun\n)\nWrite-Output $Path", `Path:string Keep:integer=7? DryRun:boolean=false?`},
		{"nushell", "def main [host: string, port: int = 22, --verbose] { print $host }", `host:string port:integer=22`},
		{"sql", "-- $1 since (date)\n-- $2 limit (int) = 100\nSELECT * FROM t WHERE at > $1 LIMIT $2", `since:string/date limit:integer=100`},
	} {
		params, main := Infer(c.runtime, c.script)
		if !main || summary(params) != c.want {
			t.Errorf("%s: main=%v\n got %s\nwant %s", c.runtime, main, summary(params), c.want)
		}
	}
	if _, main := Infer("python", "print('no main')\nif __name__ == '__main__': pass"); main {
		t.Error("a script without main has no parameters")
	}
	if Infers("go") || Infers("container") || Infers("perl") || Infers("lua") {
		t.Error("Go, Perl, Lua and containers have no main to read")
	}
}

func TestSchema(t *testing.T) {
	min := 1.0
	s := &Schema{Type: "object", Order: []string{"host", "port", "mode", "target"}, Required: []string{"host"}, Properties: map[string]*Schema{
		"host":   {Type: "string", Pattern: `^[a-z0-9.-]+$`},
		"port":   {Type: "integer", Default: 22.0, Minimum: &min},
		"mode":   {Type: "string", Enum: []any{"fast", "safe"}},
		"target": {Type: "object", Required: []string{"env"}, Properties: map[string]*Schema{"env": {Type: "string"}, "tags": {Type: "array", Items: &Schema{Type: "string"}}}},
		"token":  {Type: "string", Resource: "secret"},
	}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := s.Apply(map[string]any{"host": "web1", "mode": "safe", "target": map[string]any{"env": "prod", "tags": []any{"a"}}, "extra": 1.0})
	if err != nil || got["port"] != 22.0 || got["extra"] != 1.0 {
		t.Fatalf("defaults and pass-through: %v %v", got, err)
	}
	_, err = s.Apply(map[string]any{"port": 0.5, "mode": "slow", "target": map[string]any{"tags": []any{3.0}}, "host": "Bad Host"})
	for _, want := range []string{"host does not match", "port must be a whole number", "mode must be one of", "target.env is required", "target.tags[0] must be text"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("errors %v lack %q", err, want)
		}
	}
	if _, err = s.Apply(map[string]any{}); err == nil || !strings.Contains(err.Error(), "host is required") {
		t.Errorf("required: %v", err)
	}
	if !reflect.DeepEqual(s.Secrets(), []string{"token"}) {
		t.Errorf("secrets %v", s.Secrets())
	}
	for _, bad := range []*Schema{
		{Type: "object", Properties: map[string]*Schema{"x": {Type: "date"}}},
		{Type: "object", Properties: map[string]*Schema{"x": {Type: "string", Format: "colour"}}},
		{Type: "object", Properties: map[string]*Schema{"x": {Resource: "socket"}}},
		{Type: "object", Properties: map[string]*Schema{"bad name": {}}},
		{Type: "array"},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestMerge(t *testing.T) {
	params, _ := Infer("python", "def main(host: str, port: int = 22): pass")
	first := Merge(nil, params, true)
	if !reflect.DeepEqual(first.Order, []string{"host", "port"}) || !reflect.DeepEqual(first.Required, []string{"host"}) || first.Properties["port"].Default != 22.0 {
		t.Fatalf("first %+v", first)
	}
	// Customize, then change the signature.
	first.Properties["host"].Title, first.Properties["host"].Resource = "Server", "environment"
	first.Required = nil
	first.Properties["port"].Default = 2222.0
	params, _ = Infer("python", "def main(host: str, port: int = 22, user: str): pass")
	second := Merge(first, params, true)
	if second.Properties["host"].Title != "Server" || second.Properties["host"].Resource != "environment" || second.Properties["port"].Default != 2222.0 ||
		!reflect.DeepEqual(second.Order, []string{"host", "port", "user"}) || !reflect.DeepEqual(second.Required, []string{"user"}) {
		t.Fatalf("customizations kept: %+v %v", second, second.Required)
	}
	params, _ = Infer("python", "def main(host: str): pass")
	if third := Merge(second, params, true); len(third.Properties) != 1 {
		t.Fatalf("removed parameters go: %+v", third.Properties)
	}
	// Without main, hand-made inputs stay and inferred ones go.
	manual := &Schema{Type: "object", Order: []string{"a"}, Properties: map[string]*Schema{"a": {Type: "string"}, "host": {Type: "string", Inferred: true}}}
	if m := Merge(manual, nil, false); len(m.Properties) != 1 || m.Properties["a"] == nil || m.Main {
		t.Fatalf("manual %+v", m)
	}
}

func TestRunEnvWithoutParameters(t *testing.T) {
	env := runEnv(payload{Schema: &Schema{Main: true}}, "http://core", "token")
	if !slices.Contains(env, "WMI_ORDER=[]") {
		t.Fatalf("a main without parameters gets an empty order: %v", env)
	}
}

func TestEntry(t *testing.T) {
	rt, _ := RuntimeByID("bash")
	files, command := entry(rt, payload{Script: "echo", Arguments: map[string]any{"host": "web1", "port": 22.0, "opts": map[string]any{"a": true}},
		Schema: &Schema{Main: true, Order: []string{"host", "port", "opts", "missing"}}})
	if files["main.sh"] != "echo" || !reflect.DeepEqual(command, []string{"bash", "/work/main.sh", "web1", "22", `{"a":true}`}) {
		t.Fatalf("bash %v %v", files, command)
	}
	rt, _ = RuntimeByID("sh")
	_, command = entry(rt, payload{Script: "echo", Arguments: map[string]any{"host": "web1"}, Schema: &Schema{Main: true, Order: []string{"host"}}})
	if !reflect.DeepEqual(command, []string{"sh", "/work/main.sh", "web1"}) {
		t.Fatalf("sh %v", command)
	}
	for _, id := range []string{"perl", "lua"} {
		rt, _ = RuntimeByID(id)
		files, command = entry(rt, payload{Script: "print 1", Arguments: map[string]any{"host": "web1"}})
		if files[rt.File] != "print 1" || !reflect.DeepEqual(command, rt.Command) {
			t.Fatalf("%s %v %v", id, files, command)
		}
	}
	rt, _ = RuntimeByID("python")
	files, _ = entry(rt, payload{Script: "def main(): pass"})
	if files["action.py"] != "def main(): pass" || files["main.py"] != pythonWrapper {
		t.Fatalf("python %v", files)
	}
}
