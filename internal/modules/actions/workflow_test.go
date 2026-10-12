package actions

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const tsWorkflow = `import { action, sleep, step, task } from "./workflow.ts";

const double = task("double", async (n: number) => n * 2);

export async function main(n: number) {
  const t = await step("seed", () => 7);
  const [a, b] = await Promise.all([double(n), double(n + 1)]);
  await sleep(5);
  let failed = "";
  try {
    await action("missing", {});
  } catch (e) {
    failed = (e as Error).message;
  }
  return { t, a, b, failed };
}
`

const pyWorkflow = `import asyncio
from wmi_workflow import action, sleep, step, task

@task
async def double(n):
    return n * 2

async def main(n: int):
    t = await step("seed", lambda: 7)
    a, b = await asyncio.gather(double(n), double(n + 1))
    await sleep(5)
    failed = ""
    try:
        await action("missing", {})
    except Exception as e:
        failed = str(e)
    return {"t": t, "a": a, "b": b, "failed": failed}
`

// TestWorkflowReplay drives the workflow helpers with real interpreters,
// playing the part of RunWorkflows: replay, run the calls asked for, feed
// their results back, until the workflow returns. Tasks run in their own
// processes, as task executions do.
func TestWorkflowReplay(t *testing.T) {
	for _, c := range []struct {
		name, env, runtime, script string
	}{
		{"node", "WMI_TEST_NODE", "node", tsWorkflow},
		{"python", "WMI_TEST_PIP", "python", pyWorkflow},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := os.Getenv(c.env)
			if bin == "" {
				t.Skip("set " + c.env)
			}
			dir := t.TempDir()
			slash := filepath.ToSlash(dir)
			files := workflowFiles(c.runtime, &WorkflowExec{Mode: "orchestrate"})
			main, action := "main.ts", "action.ts"
			if c.runtime == "python" {
				main, action = "main.py", "action.py"
			}
			files[action] = c.script
			for name, body := range files {
				body = strings.ReplaceAll(body, "/work/", slash+"/")
				os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
			}
			run := func(mode, task string, args []any, state []workflowEntry) (out workflowOutput, result json.RawMessage, failed string) {
				t.Helper()
				os.Remove(filepath.Join(dir, "workflow.json"))
				os.Remove(filepath.Join(dir, "result.json"))
				raw, _ := json.Marshal(state)
				os.WriteFile(filepath.Join(dir, "workflow-state.json"), raw, 0o644)
				cmd := exec.Command(bin, main)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), `WMI_ARGS={"n":3}`, `WMI_ORDER=["n"]`, "WMI_MAIN=1", "WMI_RESULT="+slash+"/result.json")
				cmd.Env = append(cmd.Env, workflowEnv(&WorkflowExec{Mode: mode, Task: task, Args: args}, slash)...)
				output, err := cmd.CombinedOutput()
				if err != nil {
					return out, nil, string(output)
				}
				if b, err := os.ReadFile(filepath.Join(dir, "workflow.json")); err == nil {
					json.Unmarshal(b, &out)
				}
				result, _ = os.ReadFile(filepath.Join(dir, "result.json"))
				return out, result, ""
			}
			state := []workflowEntry{}
			var replays [][]string
			for replay := 1; ; replay++ {
				if replay > 6 {
					t.Fatal("too many replays")
				}
				out, result, failed := run("orchestrate", "", nil, state)
				if failed != "" {
					t.Fatalf("replay %d failed:\n%s", replay, failed)
				}
				if !out.Suspend {
					var got map[string]any
					json.Unmarshal(result, &got)
					if got["t"] != 7.0 || got["a"] != 6.0 || got["b"] != 8.0 || !strings.Contains(got["failed"].(string), "No Action missing") {
						t.Fatalf("result %s", result)
					}
					break
				}
				var asked []string
				for _, s := range out.Steps {
					state = append(state, s)
					asked = append(asked, "step "+s.Name)
				}
				for _, r := range out.Requests {
					asked = append(asked, r.Kind+" "+r.Name)
					e := workflowEntry{Seq: r.Seq, Kind: r.Kind, Name: r.Name}
					switch r.Kind {
					case "task":
						_, res, failed := run("task", r.Name, r.Args, nil)
						if failed != "" {
							t.Fatalf("task failed:\n%s", failed)
						}
						e.Result = res
					case "action":
						msg := "No Action missing in this workspace"
						e.Error = &msg
					}
					state = append(state, e)
				}
				replays = append(replays, asked)
			}
			// Parallel tasks are asked for together; the step's value is
			// recorded on the first replay.
			want := `[["step seed","task double","task double"],["sleep 5s"],["action missing"]]`
			if b, _ := json.Marshal(replays); string(b) != want {
				t.Fatalf("replays %s", b)
			}
			// A workflow that changed between replays is refused.
			changed := []workflowEntry{{Seq: 0, Kind: "task", Name: "other"}}
			if _, _, failed := run("orchestrate", "", nil, changed); !strings.Contains(failed, "The workflow changed") {
				t.Fatalf("determinism: %s", failed)
			}
		})
	}
}

func TestIsWorkflow(t *testing.T) {
	if !IsWorkflow("deno", tsWorkflow) || !IsWorkflow("python", pyWorkflow) || IsWorkflow("python", "import os") || IsWorkflow("go", tsWorkflow) {
		t.Fatal("detection")
	}
	if m, _ := manifestFor(depInput{Runtime: "python", Script: pyWorkflow}); m != nil {
		t.Fatalf("the helpers are not a package: %+v", m)
	}
	if refs := referencedModules("node", tsWorkflow); len(refs) != 0 {
		t.Fatalf("the helpers are not a shared module: %v", refs)
	}
}
