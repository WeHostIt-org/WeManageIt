package actions

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWrappers runs each runtime's wrapper with a real interpreter, named by
// an environment variable, to check that main receives the inputs in order
// and that its return value becomes the result. /work is a temporary folder.
func TestWrappers(t *testing.T) {
	cases := []struct {
		runtime, variable, script string
		want                      map[string]any
	}{
		{"node", "WMI_TEST_NODE", `export async function main(name: string, count: number = 1, tags: string[] = []) {
  console.log("hello", name);
  return { greeting: "hi " + name, double: count * 2, tags };
}`, map[string]any{"greeting": "hi web1", "double": 6.0, "tags": []any{"a", "b"}}},
		{"python", "WMI_TEST_PYTHON", `import os

def main(name: str, count: int = 1, tags: list[str] = []):
    print("hello", name)
    return {"greeting": "hi " + name, "double": count * 2, "tags": tags}

if __name__ == "__main__":
    raise SystemExit("main is called by the wrapper")
`, map[string]any{"greeting": "hi web1", "double": 6.0, "tags": []any{"a", "b"}}},
		{"php", "WMI_TEST_PHP", `<?php
function main(string $name, int $count = 1, array $tags = []) {
    echo "hello $name\n";
    return ["greeting" => "hi " . $name, "double" => $count * 2, "tags" => $tags];
}
`, map[string]any{"greeting": "hi web1", "double": 6.0, "tags": []any{"a", "b"}}},
		{"ruby", "WMI_TEST_RUBY", `def main(name, count = 1, tags = [])
  puts "hello #{name}"
  { greeting: "hi #{name}", double: count * 2, tags: tags }
end
`, map[string]any{"greeting": "hi web1", "double": 6.0, "tags": []any{"a", "b"}}},
		{"powershell", "WMI_TEST_PWSH", `param([string]$Name, [int]$Count = 1, [string[]]$Tags)
Write-Host "hello $Name"
@{ greeting = "hi $Name"; double = $Count * 2; tags = $Tags } | ConvertTo-Json -Compress | Set-Content -Path $env:WMI_RESULT
`, map[string]any{"greeting": "hi web1", "double": 6.0, "tags": []any{"a", "b"}}},
		{"bash", "WMI_TEST_BASH", `name="$1"
count="${2:-1}"
echo "hello $name"
printf '{"greeting":"hi %s","double":%d}' "$name" $((count * 2)) > "$WMI_RESULT"
`, map[string]any{"greeting": "hi web1", "double": 6.0}},
		{"sh", "WMI_TEST_SH", `name="$1"
count="${2:-1}"
echo "hello $name"
printf '{"greeting":"hi %s","double":%d}' "$name" $((count * 2)) > "$WMI_RESULT"
`, map[string]any{"greeting": "hi web1", "double": 6.0}},
		// Perl and Lua have no main: they read WMI_ARGS and write WMI_RESULT.
		{"perl", "WMI_TEST_PERL", `use strict;
use JSON::PP;
my $args = decode_json($ENV{WMI_ARGS});
print "hello $args->{name}\n";
open my $out, ">", $ENV{WMI_RESULT} or die $!;
print $out encode_json({ greeting => "hi $args->{name}", double => $args->{count} * 2 });
close $out;
`, map[string]any{"greeting": "hi web1", "double": 6.0}},
		{"lua", "WMI_TEST_LUA", `local name = os.getenv("WMI_ARGS"):match('"name":"([^"]*)"')
local count = tonumber(os.getenv("WMI_ARGS"):match('"count":(%d+)'))
print("hello " .. name)
local out = io.open(os.getenv("WMI_RESULT"), "w")
out:write(string.format('{"greeting":"hi %s","double":%d}', name, count * 2))
out:close()
`, map[string]any{"greeting": "hi web1", "double": 6.0}},
	}
	ran := 0
	for _, c := range cases {
		interpreter := os.Getenv(c.variable)
		if interpreter == "" {
			t.Logf("%s skipped: set %s", c.runtime, c.variable)
			continue
		}
		ran++
		t.Run(c.runtime, func(t *testing.T) {
			rt, _ := RuntimeByID(c.runtime)
			given := map[string]any{"name": "web1", "Name": "web1", "count": 3.0, "Count": 3.0, "tags": []any{"a", "b"}, "Tags": []any{"a", "b"}}
			p := payload{Script: c.script, Arguments: given}
			if Infers(c.runtime) {
				params, main := Infer(c.runtime, c.script)
				if !main {
					t.Fatal("no parameters inferred")
				}
				schema := Merge(nil, params, true)
				if c.runtime == "bash" || c.runtime == "sh" {
					given["count"] = "3" // Shell parameters are text.
				}
				inputs, err := schema.Apply(given)
				if err != nil {
					t.Fatal(err)
				}
				p = payload{Script: c.script, Arguments: inputs, Schema: schema}
			}
			files, command := entry(rt, p)
			dir := filepath.ToSlash(t.TempDir())
			local := func(s string) string { return strings.ReplaceAll(s, "/work/", dir+"/") }
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(local(content)), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{}
			switch c.runtime {
			case "powershell":
				args = []string{"-NoLogo", "-NonInteractive", "-File", dir + "/wrapper.ps1"}
			default:
				for _, a := range command[1:] {
					args = append(args, local(a))
				}
			}
			cmd := exec.Command(interpreter, args...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), append(runEnv(p, "http://127.0.0.1:1", "token"), "WMI_RESULT="+dir+"/result.json")...)
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, output)
			}
			if !strings.Contains(string(output), "hello web1") {
				t.Fatalf("output %s", output)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "result.json"))
			if err != nil {
				t.Fatalf("no result: %v\n%s", err, output)
			}
			var got map[string]any
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("result %s: %v", raw, err)
			}
			for k, v := range c.want {
				if b1, _ := json.Marshal(v); string(b1) != func() string { b2, _ := json.Marshal(got[k]); return string(b2) }() {
					t.Fatalf("%s = %v, want %v (%s)", k, got[k], v, raw)
				}
			}
		})
	}
	if ran == 0 {
		t.Skip("no interpreters configured")
	}
}
