# Coding Agent

Coding Agent gives a task to an agent that works on files: Claude Code, Codex CLI, a command of your own, or a program you write with an agent SDK. It runs as an execution of its own, in a container of a [sandbox template](../AGENT-LIBRARY.md#sandbox-templates), once for each item.

The model's key never enters the container. The agent reaches its model through Core, which adds the key, applies the workspace's [AI policy and limits](../FLOWS-AI.md) and counts the usage.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Model Credential (`credential`) | The AI provider Credential Core uses for the agent's calls. Claude Code needs an Anthropic one, and Codex CLI an OpenAI one or a server with the Responses API. Optional for your own command or code. | none |
| Agent (`agent`) | `claude`, `codex`, `command` or `code`. | `claude` |
| Sandbox Template (`sandbox`) | Required. The container it works in. Its network cannot be None. | none |
| Task (`task`) | Required. What to do, up to 1 MB. | `{{ $json.task }}` |
| Command (`command`) | With `command`: runs with `sh` in the workspace folder. | none |
| Language (`language`) | With `code`: `python` or `javascript`. | `python` |
| Agent Code (`code`) | With `code`: the program. | none |
| Model (`model`) | The only model the agent may use, its helpers included. Empty lets the agent choose, within the AI policy. | empty |
| Volume (`volume`) | A [volume](../AGENT-LIBRARY.md#volumes) mounted at `/workspace`, which keeps files and the agent's session. Without one, the workspace folder is empty and goes with the container. | none |
| Continue Session (`session`) | For Claude Code and Codex CLI, with a volume: runs with the same key continue where the last one stopped. | empty |
| Copy Artifacts To (`artifacts`) | A folder of the workspace's storage for the files the agent hands over; see [Artifacts](../AGENT-LIBRARY.md#artifacts). | none |
| Setup Command (`setup`) | Runs with `sh` in the workspace folder first, such as a `git clone` or an install. | none |
| Most Turns (`maxTurns`) | For Claude Code: how many turns it may take. | no limit |
| Most Tokens (`maxTokens`) | Its model calls stop once the run used this many, cached ones included. A call that is under way finishes. | no limit |
| Let It Call WeManageIt (`api`) | Its token then also opens the API, as whoever runs the Flow. | off |

## What It Finds in the Container

It runs as user 1000, in `/workspace` when it has a volume.

| Name | Holds |
|---|---|
| `/work/task.md`, `WMI_TASK_FILE` | The task. |
| `WMI_ARTIFACTS` | The folder for files to hand over. |
| `WMI_RESULT` | A file; JSON written there becomes the node's output. |
| `ANTHROPIC_BASE_URL`, `ANTHROPIC_AUTH_TOKEN` | Core's address for Anthropic models, and the run's token. |
| `OPENAI_BASE_URL`, `OPENAI_API_KEY` | The same for OpenAI models. |
| `WMI_MODEL` | The model, when you set one. |

The Claude Agent SDK, the OpenAI Agents SDK and most other libraries read these variables, so your own program needs no key. Core passes on messages, responses, chat completions, token counts and the model list, and refuses everything else.

Claude Code and Codex CLI are used from the image when it has them. Otherwise the node installs them with npm: into the volume, where later runs find them, or for that run only. An image with the CLI in it starts faster.

## Output

One item for each input item:

```json
{
  "agent": "claude",
  "execution": "1f0c…",
  "result": "Fixed the rounding in total() and added a test.",
  "session": "7c1e…",
  "turns": 14,
  "durationMs": 183000,
  "usage": { "calls": 22, "inputTokens": 5100, "outputTokens": 8200, "cacheReadTokens": 310000, "cacheWriteTokens": 41000, "costUsd": 0.61 },
  "artifacts": [{ "key": "agent-files/1f0c…/report.md", "size": 2048 }]
}
```

`result` is the agent's last message. For your own command or code it is what it printed, or the fields of the object it wrote to `WMI_RESULT`. The execution's log follows the agent's steps as they happen.

## Reusing It

Put a Coding Agent in a Flow with inputs, and other Flows run it with [Run Flow](run-flow.md), as a step or as a tool of an [AI Agent](ai-agent.md). The template and the volume are in the Agent Library, so several Flows can share them.

## Good to Know

- A session is continued only after a run that finished. A failed run starts it afresh next time; the files stay.
- Claude Code runs without permission prompts and Codex CLI without its own sandbox, because nobody can answer them there. The container is the limit: give it only the network, folders and volume the task needs.
- An agent reads files and pages that others wrote, and those can hold instructions. Leave **Let It Call WeManageIt** off unless the task needs it, and put an [Approval](approval.md) before steps that change something.
- The Flow run is cancelled with its container.
- An [Evaluation](../FLOW-EVALUATIONS.md) skips it unless you list it under **Allowed to Run**, because it changes its volume and may change more.
