package flows

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wemanageit/internal/modules/flows/llm"
)

// TestCoderScriptCodex runs agent.sh with a stand-in Codex CLI: its
// provider is Core, the key stays out, and a session goes on only after a
// run that finished. Other sessions keep apart.
func TestCoderScriptCodex(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh required")
	}
	root := t.TempDir()
	for _, d := range []string{"work", "workspace", "bin", "tmp"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	write := func(name, body string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("work/task.md", "Fix it", 0o644)
	write("work/notes.md", coderNotes, 0o644)
	write("bin/codex", "#!/bin/sh\necho \"args: $*\"\ncat \"$CODEX_HOME/config.toml\"\ntail -n 1\n[ ! -f \"$WMI_WORKSPACE/broken\" ]\n", 0o755)
	run := func(session, model string) (string, error) {
		s := coderScript("codex", model, session, true, 0, "")
		s = strings.NewReplacer("/work/", root+"/work/", "=/workspace", "="+root+"/workspace", "/tmp/prompt.md", root+"/tmp/prompt.md").Replace(s)
		cmd := exec.Command("sh", "-c", s)
		cmd.Env = []string{"PATH=" + root + "/bin:" + os.Getenv("PATH"), "HOME=" + root + "/tmp", "WMI_API_URL=https://core.example", "WMI_TOKEN=wmia_x"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	write("workspace/broken", "", 0o644)
	if out, err := run("issue 7'; rm -rf x", "gpt-5.1-codex"); err == nil || strings.Contains(out, "Continuing") {
		t.Fatal(out, err)
	}
	os.Remove(filepath.Join(root, "workspace/broken"))
	out, err := run("issue 7'; rm -rf x", "gpt-5.1-codex")
	if err != nil || strings.Contains(out, "Continuing") {
		t.Fatal(out, err)
	}
	for _, want := range []string{"args: exec --json --skip-git-repo-check --sandbox danger-full-access --model gpt-5.1-codex -\n", `base_url = "https://core.example/hooks/agent-models/v1"`, `env_key = "OPENAI_API_KEY"`, "Fix it"} {
		if !strings.Contains(out, want) {
			t.Fatalf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "wmia_x") {
		t.Fatal("the token was written down")
	}
	if out, _ = run("issue 7'; rm -rf x", ""); !strings.Contains(out, "danger-full-access resume --last -\n") {
		t.Fatal(out)
	}
	if out, _ = run("another", ""); strings.Contains(out, "resume") {
		t.Fatal(out)
	}
	if out, _ = run("", ""); strings.Contains(out, "resume") {
		t.Fatal(out)
	}
}

// TestAgentMeter reads usage from every shape the providers answer with.
func TestAgentMeter(t *testing.T) {
	for name, c := range map[string]struct {
		body   string
		stream bool
		want   llm.Usage
	}{
		"messages":         {`{"usage":{"input_tokens":5,"output_tokens":3,"cache_read_input_tokens":2,"cache_creation_input_tokens":4,"server_tool_use":{"web_search_requests":1}}}`, false, llm.Usage{Input: 5, Output: 3, CacheRead: 2, CacheWrite: 4, WebSearches: 1}},
		"messages stream":  {"event: message_start\ndata: {\"message\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\ndata: {\"usage\":{\"output_tokens\":9}}", true, llm.Usage{Input: 5, Output: 9}},
		"responses stream": {"data: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":4,\"input_tokens_details\":{\"cached_tokens\":6}}}}\n\ndata: [DONE]\n", true, llm.Usage{Input: 4, Output: 4, CacheRead: 6}},
		"chat":             {`{"usage":{"prompt_tokens":8,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":3}}}`, false, llm.Usage{Input: 5, Output: 2, CacheRead: 3}},
		"no usage":         {"data: {}\n", true, llm.Usage{}},
	} {
		// However the answer arrives, the counts are the same.
		for _, step := range []int{1, 7, len(c.body)} {
			var m agentMeter
			for b := []byte(c.body); len(b) > 0; {
				n := min(step, len(b))
				m.read(b[:n], c.stream)
				b = b[n:]
			}
			if got := m.done(c.stream); got != c.want {
				t.Errorf("%s in steps of %d: %+v", name, step, got)
			}
		}
	}
}
