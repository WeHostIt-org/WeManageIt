package flows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/jobs"
)

// Coding Agent runs Claude Code, Codex CLI or an agent of one's own on a
// task, as an execution of its own in a sandbox template's container
// (docs/flow-nodes/coding-agent.md). The model Credential's key stays in
// Core: the run calls its model through agentmodels.go with a token that
// ends with it.

func init() { registerNode(coderNode{}) }

type coderNode struct{}

const coderType = "ai.coder"

// AgentSteps runs coding agents; the actions module provides it.
type AgentSteps interface {
	SnapshotAgent(ctx context.Context, workspaceID, ownerID, name string, settings actions.Settings) (actions.Snapshot, error)
	AgentGrantOf(ctx context.Context, token string) (actions.AgentGrant, error)
	AgentUseOf(ctx context.Context, job string) actions.AgentUse
	AddAgentUse(ctx context.Context, job string, add actions.AgentUse) error
	Artifacts(ctx context.Context, job string) []actions.Artifact
}

var (
	coderAgents    = []string{"claude", "codex", "command", "code"}
	coderLanguages = []string{"python", "javascript"}
)

const maxCoderTask = 1 << 20

func coderProviders() []string {
	out := []string{}
	for _, p := range llm.Providers {
		if p.Chat && (p.API == "anthropic" || p.API == "openai") {
			out = append(out, p.Name)
		}
	}
	return out
}

func (coderNode) Spec() NodeSpec {
	return NodeSpec{Type: coderType, Version: 1, Title: "Coding Agent", Group: "ai", Mode: "perItem", PerItem: true, ChildJob: true, Icon: "bot", Docs: "flow-nodes/coding-agent.md",
		Description: "Runs Claude Code, Codex CLI or your own agent on a task, in a sandbox of the Agent Library.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Model Credential", Types: coderProviders()}},
		Parameters: []ParamSpec{
			{Name: "agent", Label: "Agent", Type: "options", Options: coderAgents, Default: "claude", Choices: []Choice{
				{Value: "claude", Label: "Claude Code"}, {Value: "codex", Label: "Codex CLI"}, {Value: "command", Label: "Your Own Command"}, {Value: "code", Label: "Your Own Code"}}},
			{Name: "sandbox", Label: "Sandbox Template", Type: "sandboxTemplate", Required: true,
				Description: "The container it works in: its image, limits, network and server."},
			{Name: "task", Label: "Task", Type: "markdown", Required: true, Default: "{{ $json.task }}"},
			{Name: "command", Label: "Command", Type: "string", ShowWhen: show("agent", "command"), Placeholder: "my-agent --task /work/task.md",
				Description: "Runs with sh in the workspace folder. The task is in /work/task.md and WMI_TASK_FILE names it."},
			{Name: "language", Label: "Language", Type: "options", Options: coderLanguages, Default: "python", ShowWhen: show("agent", "code")},
			{Name: "code", Label: "Agent Code", Type: "code", ShowWhen: show("agent", "code"),
				Description: "Such as a program that uses the Claude Agent SDK or the OpenAI Agents SDK; both find the model through their usual environment variables."},
			{Name: "model", Label: "Model", Type: "string", Description: "The only model it may use. Empty lets the agent choose, within the workspace's AI policy."},
			{Name: "volume", Label: "Volume", Type: "agentVolume", Default: "", Description: "Mounted at /workspace. Keeps files and the agent's session."},
			{Name: "session", Label: "Continue Session", Type: "string", ShowWhen: show("agent", []any{"claude", "codex"}), Placeholder: "{{ $json.issue }}",
				Description: "Runs with the same key continue where the last one stopped. Needs a volume."},
			{Name: "artifacts", Label: "Copy Artifacts To", Type: "string", Placeholder: "agent-files",
				Description: "A folder of the workspace's storage. The agent hands over files in /work/artifacts; they are copied when the run ends."},
			{Name: "setup", Label: "Setup Command", Type: "string", Advanced: true, Placeholder: "pip install --user claude-agent-sdk",
				Description: "Runs with sh in the workspace folder before the agent starts."},
			{Name: "maxTurns", Label: "Most Turns", Type: "number", Advanced: true, ShowWhen: show("agent", "claude"), Description: "Empty is no limit of its own."},
			{Name: "maxTokens", Label: "Most Tokens", Type: "number", Advanced: true, Description: "Model calls stop once the run used this many, cached ones included. Empty leaves it to the workspace's AI limits."},
			{Name: "api", Label: "Let It Call WeManageIt", Type: "boolean", Default: false, Advanced: true,
				Description: "Its token (WMI_TOKEN) then also opens the API as whoever runs the Flow. Off, it only reaches the model."},
		}}
}

func (coderNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (coderNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "agent", coderAgents, problem)
	checkOption(n, "language", coderLanguages, problem)
	agent := optionOr(n, "agent", "claude")
	if paramString(n, "sandbox") == "" {
		problem("choose a sandbox template")
	}
	if n.Parameters["task"] != nil && strings.TrimSpace(paramString(n, "task")) == "" {
		problem("write the task")
	}
	switch {
	case (agent == "claude" || agent == "codex") && credentialRef(n, "credential") == "":
		problem("choose the Model Credential")
	case agent == "command" && strings.TrimSpace(paramString(n, "command")) == "":
		problem("write the command")
	case agent == "code" && strings.TrimSpace(paramString(n, "code")) == "":
		problem("write the agent's code")
	}
	if (agent == "claude" || agent == "codex") && strings.TrimSpace(paramString(n, "session")) != "" && paramString(n, "volume") == "" {
		problem("continuing a session needs a volume that keeps it")
	}
	for _, k := range []string{"maxTurns", "maxTokens"} {
		if v, ok := n.Parameters[k].(float64); ok && v < 1 {
			problem("%s is 1 or more", map[string]string{"maxTurns": "most turns", "maxTokens": "most tokens"}[k])
		}
	}
}

// coderSettings are the execution settings a Coding Agent's parameters
// give; none of them takes expressions, so a run is checked before it
// starts.
func coderSettings(n *Node) (actions.Settings, error) {
	s := actions.Settings{Placement: actions.PlacementContainer, Template: paramString(n, "sandbox"), Command: "sh /work/agent.sh"}
	if v := paramString(n, "volume"); v != "" {
		s.Volumes = []actions.Volume{{Name: v, Path: "/workspace"}}
	}
	if to := strings.TrimSpace(paramString(n, "artifacts")); to != "" {
		s.Artifacts = &actions.Artifacts{To: to}
	}
	for _, k := range []string{"sandbox", "volume", "artifacts"} {
		if strings.Contains(paramString(n, k), "{{") {
			return s, fmt.Errorf("choose the %s itself, not an expression", map[string]string{"sandbox": "sandbox template", "volume": "volume", "artifacts": "storage folder"}[k])
		}
	}
	return s, nil
}

// planCoder captures a Coding Agent for a run.
func (m *Module) planCoder(ctx context.Context, workspace, owner, name string, n *Node) (actions.Snapshot, error) {
	steps, ok := m.Actions.(AgentSteps)
	if !ok {
		return actions.Snapshot{}, errors.New("coding agents are not available")
	}
	s, err := coderSettings(n)
	if err != nil {
		return actions.Snapshot{}, err
	}
	return steps.SnapshotAgent(ctx, workspace, owner, name, s)
}

// quoted is a value as one word of a shell script.
func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// coderNotes tell an agent where it is.
const coderNotes = `You run unattended in a disposable container; nobody can answer questions, so decide and carry on.
Your current directory is your workspace. Put every file you hand over in the folder that $WMI_ARTIFACTS names, if it is set.
End with a short summary of what you did and what is left.
`

// coderScript is agent.sh: it prepares the workspace, installs the agent's
// CLI if the image has none, and runs it.
func coderScript(agent, model, session string, volume bool, turns int, language string) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("set -eu")
	if volume {
		w("WMI_WORKSPACE=/workspace\nWMI_STATE=/workspace/.agent")
	} else {
		w("WMI_WORKSPACE=/tmp/workspace\nWMI_STATE=/tmp/agent")
	}
	w(`WMI_TOOLS="$WMI_STATE/tools"
export WMI_WORKSPACE WMI_TASK_FILE=/work/task.md WMI_RESULT=/work/result.json
export HOME="${HOME:-/tmp}" PATH="$WMI_TOOLS/node_modules/.bin:${HOME:-/tmp}/.local/bin:$PATH"
mkdir -p "$WMI_WORKSPACE" "$WMI_TOOLS"
cd "$WMI_WORKSPACE"
# The model is reached through WeManageIt, which adds the key.
export ANTHROPIC_BASE_URL="$WMI_API_URL/hooks/agent-models" ANTHROPIC_AUTH_TOKEN="$WMI_TOKEN"
export OPENAI_BASE_URL="$WMI_API_URL/hooks/agent-models/v1" OPENAI_API_KEY="$WMI_TOKEN"
export CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`)
	if model != "" {
		w("export WMI_MODEL=%s", quoted(model))
	}
	home := "run"
	if session != "" {
		sum := sha256.Sum256([]byte(agent + "\x00" + session))
		home = hex.EncodeToString(sum[:8])
	}
	w(`if [ -f /work/setup.sh ]; then echo "Running the setup command."; sh -e /work/setup.sh; fi`)
	install := func(command, pkg, title string) {
		w(`if ! command -v %s >/dev/null 2>&1; then
 command -v npm >/dev/null 2>&1 || { echo "The image has neither %s nor npm to install it; choose another image in the sandbox template." >&2; exit 1; }
 echo "Installing %s."
 npm install --prefix "$WMI_TOOLS" --no-fund --no-audit --loglevel=error %s
fi`, command, title, title, pkg)
	}
	resume := "false"
	if session != "" {
		resume = `[ -f "$WMI_HOME/started" ]`
	}
	switch agent {
	case "claude":
		if model != "" {
			// Helpers and background work use the same model.
			w(`export ANTHROPIC_MODEL="$WMI_MODEL" ANTHROPIC_DEFAULT_OPUS_MODEL="$WMI_MODEL" ANTHROPIC_DEFAULT_SONNET_MODEL="$WMI_MODEL" ANTHROPIC_DEFAULT_HAIKU_MODEL="$WMI_MODEL"`)
		}
		install("claude", "@anthropic-ai/claude-code", "Claude Code")
		w("WMI_HOME=\"$WMI_STATE/sessions/%s\"\nexport CLAUDE_CONFIG_DIR=\"$WMI_HOME/claude\"\nmkdir -p \"$CLAUDE_CONFIG_DIR\"", home)
		w(`set -- -p --output-format stream-json --verbose --dangerously-skip-permissions --append-system-prompt-file /work/notes.md`)
		if turns > 0 {
			w(`set -- "$@" --max-turns %d`, turns)
		}
		w(`if %s; then echo "Continuing the session."; set -- "$@" --continue; fi
claude "$@" < /work/task.md
touch "$WMI_HOME/started"`, resume)
	case "codex":
		install("codex", "@openai/codex", "Codex CLI")
		w("WMI_HOME=\"$WMI_STATE/sessions/%s\"\nexport CODEX_HOME=\"$WMI_HOME/codex\"\nmkdir -p \"$CODEX_HOME\"", home)
		w(`cat > "$CODEX_HOME/config.toml" <<TOML
model_provider = "wemanageit"
[model_providers.wemanageit]
name = "WeManageIt"
base_url = "$OPENAI_BASE_URL"
env_key = "OPENAI_API_KEY"
wire_api = "responses"
TOML
set -- exec --json --skip-git-repo-check --sandbox danger-full-access`)
		if model != "" {
			w(`set -- "$@" --model "$WMI_MODEL"`)
		}
		w(`if %s; then echo "Continuing the session."; set -- "$@" resume --last; fi
{ cat /work/notes.md; echo; cat /work/task.md; } > /tmp/prompt.md
codex "$@" - < /tmp/prompt.md
touch "$WMI_HOME/started"`, resume)
	case "command":
		w("exec sh -e /work/command.sh")
	case "code":
		if language == "javascript" {
			w("exec node /work/agent.mjs")
		} else {
			w("exec python3 -u /work/agent.py")
		}
	}
	return b.String()
}

func (coderNode) Run(ctx context.Context, c *NodeCall) (_ [][]Item, err error) {
	r, n := c.r, c.Node
	steps, ok := r.m.Actions.(AgentSteps)
	if !ok {
		return nil, errors.New("coding agents are not available")
	}
	snap, ok := r.p.Steps[r.prefix+n.ID]
	if !ok {
		return nil, errors.New("the node was not resolved")
	}
	p, err := c.ParamsExcept(0, "code")
	if err != nil {
		return nil, err
	}
	agent, task := optionOr(n, "agent", "claude"), strings.TrimSpace(str(p["task"]))
	if items := c.input0(); p["task"] == nil && len(items) > 0 {
		task = strings.TrimSpace(str(items[0].JSON["task"]))
	}
	switch {
	case task == "":
		return nil, errors.New("the task is empty for this item")
	case len(task) > maxCoderTask:
		return nil, errors.New("the task is over 1 MB; put long material in the volume or a file the agent can fetch")
	}
	session, volume := strings.TrimSpace(str(p["session"])), paramString(n, "volume") != ""
	if agent != "claude" && agent != "codex" || !volume {
		session = ""
	}
	model := strings.TrimSpace(str(p["model"]))
	turns, _ := num(p["maxTurns"])
	most, _ := num(p["maxTokens"])
	api, _ := p["api"].(bool)
	grant := actions.AgentGrant{Workspace: r.p.WorkspaceID, Flow: r.p.FlowID, Run: r.id, Node: n.Name, Model: model, MaxTokens: int64(most), API: api}
	am := &aiModel{user: r.actor.ID, name: model}
	if credentialRef(n, "credential") != "" {
		info, err := c.Credential(ctx, "credential")
		if err != nil {
			return nil, err
		}
		prov, _ := llm.ProviderOf(info.Type)
		if agent == "claude" && prov.API != "anthropic" {
			return nil, fmt.Errorf("Claude Code needs an Anthropic Credential; %s is for %s", info.Name, prov.Title)
		}
		if agent == "codex" && prov.API != "openai" {
			return nil, fmt.Errorf("Codex CLI needs an OpenAI Credential, or one of a server with the Responses API; %s is for %s", info.Name, prov.Title)
		}
		use, err := c.use("credential")
		if err != nil {
			return nil, err
		}
		if c.creds != nil {
			c.creds.add(use)
		}
		grant.Credential, am.provider, am.endpoint = use.Credential, prov.Name, endpointOf(prov, info.BaseURL)
		// Refused before a container starts, and again at every call.
		_, release, err := r.m.aiAllowed(ctx, am.user, am.provider, am.endpoint, model)
		if err != nil {
			return nil, err
		}
		release()
		if err := r.m.checkAILimit(ctx, r.p.WorkspaceID, am.provider); err != nil {
			return nil, err
		}
	}
	language := optionOr(n, "language", "python")
	snap.Files = map[string]string{"agent.sh": coderScript(agent, model, session, volume, int(turns), language), "task.md": task + "\n", "notes.md": coderNotes}
	if s := strings.TrimSpace(str(p["setup"])); s != "" {
		snap.Files["setup.sh"] = s + "\n"
	}
	switch agent {
	case "command":
		snap.Files["command.sh"] = str(p["command"]) + "\n"
	case "code":
		snap.Files[map[string]string{"python": "agent.py", "javascript": "agent.mjs"}[language]] = paramString(n, "code")
	}
	snap.Agent = &grant
	prepared, err := r.m.Actions.PrepareStep(snap, map[string]any{}, fmt.Sprintf("Flow %s: %s", r.p.Name, n.Name), n.Settings.Timeout, r.p.Caps...)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	child, res, err := r.runChild(ctx, c, prepared)
	tally := &aiTally{}
	out := map[string]any{"agent": agent, "execution": child, "durationMs": time.Since(started).Milliseconds()}
	if child != "" {
		use := steps.AgentUseOf(context.WithoutCancel(ctx), child)
		if use.Calls > 0 {
			tally.calls, tally.micros, tally.unpriced = int(use.Calls), use.Micros, use.Unpriced
			tally.usage = llm.Usage{Input: use.Input, Output: use.Output, CacheRead: use.CacheRead, CacheWrite: use.CacheWrite}
			if am.name == "" {
				am.name = use.Model
			}
		}
		c.auditAI(ctx, am, tally, err)
		out["usage"] = tally.usageJSON()
		files := []any{}
		for _, a := range steps.Artifacts(context.WithoutCancel(ctx), child) {
			files = append(files, map[string]any{"key": a.Key, "size": a.Size})
		}
		out["artifacts"] = files
	}
	if err != nil {
		return nil, err
	}
	switch v := res.(type) {
	case map[string]any:
		for k, x := range v {
			if _, taken := out[k]; !taken {
				out[k] = x
			}
		}
	default:
		out["result"] = res
	}
	c.legacy(out)
	return one([]Item{{JSON: out}}), nil
}

// runChild queues a child execution for a node, waits for it and returns
// what it returned.
func (r *graphRun) runChild(ctx context.Context, c *NodeCall, prepared jobs.Prepared) (string, any, error) {
	n := c.Node
	r.store.mu.Lock()
	r.store.stage++
	stage := r.store.stage
	r.store.mu.Unlock()
	child, err := r.m.Jobs.EnqueueChild(ctx, r.parent, stage, prepared)
	if err != nil {
		return "", nil, err
	}
	r.change(c.Path, func(rec *nodeRec) {
		if !slices.Contains(rec.JobIDs, child.ID) {
			rec.JobIDs = append(rec.JobIDs, child.ID)
		}
	})
	r.logf("%s: queued %s [%s].", n.Name, child.Label, child.ID)
	res, err := r.m.awaitChild(ctx, child.ID, func(state string) { r.logf("%s: %s.", n.Name, state) })
	return child.ID, res, err
}
